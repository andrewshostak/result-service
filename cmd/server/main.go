package main

import (
	"context"
	"fmt"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/andrewshostak/result-service/config"
	fotmobscrapingapi "github.com/andrewshostak/result-service/internal/adapters/http/client/fotmobscraping"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/notifier"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/task"
	"github.com/andrewshostak/result-service/internal/adapters/http/server/handler"
	"github.com/andrewshostak/result-service/internal/adapters/repository"
	"github.com/andrewshostak/result-service/internal/app/alias"
	"github.com/andrewshostak/result-service/internal/app/match"
	fotmobscrapingmatch "github.com/andrewshostak/result-service/internal/app/match/fotmobscraping"
	"github.com/andrewshostak/result-service/internal/app/subscription"
	"github.com/andrewshostak/result-service/internal/infra/cloudtasks"
	"github.com/andrewshostak/result-service/internal/infra/crypto"
	"github.com/andrewshostak/result-service/internal/infra/googleauth"
	"github.com/andrewshostak/result-service/internal/infra/http/server"
	"github.com/andrewshostak/result-service/internal/infra/http/server/middleware"
	loggerinternal "github.com/andrewshostak/result-service/internal/infra/logger"
	"github.com/andrewshostak/result-service/internal/infra/postgres"
	"github.com/gin-gonic/gin"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/spf13/cobra"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "run",
		Short: "Server starts running the server",
		Run:   startServer,
	}

	if err := rootCmd.Execute(); err != nil {
		panic(err)
	}
}

func startServer(_ *cobra.Command, _ []string) {
	cfg := config.Parse[config.Server]()

	logger := loggerinternal.SetupLogger()

	db := postgres.EstablishDatabaseConnection(cfg.PG)
	httpClient := http.Client{Timeout: cfg.App.Timeout - (2 * time.Second)}
	cipher := crypto.NewCipher(cfg.App.EncryptionKey)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	cloudTasksClient, err := cloudtasks.NewClient(ctx, gin.Mode(), cfg.GoogleCloud)
	if err != nil {
		panic(err)
	}

	defer cloudTasksClient.Close()

	var googleTokenValidator middleware.GoogleTokenValidator = googleauth.NewValidator()
	if gin.Mode() == gin.TestMode {
		googleTokenValidator = googleauth.NewNoopValidator()
	}

	fotmobScrapingClient := fotmobscrapingapi.NewClient(&httpClient, logger, cfg.Fotmob)
	notifierClient := notifier.NewNotifierClient(&httpClient, logger)
	taskClient := task.NewClient(cfg.GoogleCloud, cloudTasksClient)

	aliasRepository := repository.NewAliasRepository(db)
	matchRepository := repository.NewMatchRepository(db)
	providerTeamRepository := repository.NewProviderTeamRepository(db)
	providerMatchRepository := repository.NewProviderMatchRepository(db)
	subscriptionRepository := repository.NewSubscriptionRepository(db, cipher)
	checkResultTaskRepository := repository.NewCheckResultTaskRepository(db)

	// Only one provider for now: with several, concurrent writes to Match's shared result status can race
	// (see docs/match_result_reconciliation.md) - don't add a second one before that's addressed.
	matchProviders := []match.MatchProvider{
		fotmobscrapingmatch.NewService(fotmobScrapingClient),
	}

	matchService := match.NewMatchService(
		cfg.Result,
		aliasRepository,
		matchRepository,
		providerTeamRepository,
		providerMatchRepository,
		checkResultTaskRepository,
		matchProviders,
		taskClient,
		logger,
	)
	subscriptionService := subscription.NewSubscriptionService(subscriptionRepository, matchRepository, aliasRepository, checkResultTaskRepository, taskClient, logger)
	aliasService := alias.NewAliasService(aliasRepository, logger)
	resultCheckerService := match.NewResultCheckerService(
		cfg.Result,
		matchRepository,
		providerTeamRepository,
		providerMatchRepository,
		subscriptionRepository,
		checkResultTaskRepository,
		taskClient,
		matchProviders,
		logger,
	)
	subscriberNotifierService := subscription.NewSubscriberNotifierService(subscriptionRepository, matchRepository, notifierClient, logger)

	r, err := server.NewServer(cfg, googleTokenValidator, server.Handlers{
		MatchHandler:        handler.NewMatchHandler(matchService),
		SubscriptionHandler: handler.NewSubscriptionHandler(subscriptionService),
		AliasHandler:        handler.NewAliasHandler(aliasService),
		TriggerHandler:      handler.NewTriggerHandler(resultCheckerService, subscriberNotifierService),
	}, logger)
	if err != nil {
		panic(fmt.Errorf("failed to configure server: %w", err))
	}

	logger.Info().Msg("starting server")

	if err := server.Serve(ctx, r, fmt.Sprintf(":%s", cfg.App.Port), cfg.App.ShutdownTimeout, logger); err != nil {
		logger.Error().Err(err).Msg("server stopped unexpectedly")
	}

	if err := postgres.CloseDatabaseConnection(db); err != nil {
		logger.Error().Err(err).Msg("failed to close database connection")
	}

	logger.Info().Msg("shutdown complete")
}
