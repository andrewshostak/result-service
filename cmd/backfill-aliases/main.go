package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmob"
	"github.com/andrewshostak/result-service/internal/adapters/repository"
	"github.com/andrewshostak/result-service/internal/app/alias"
	loggerinternal "github.com/andrewshostak/result-service/internal/infra/logger"
	"github.com/andrewshostak/result-service/internal/infra/postgres"
	"github.com/spf13/cobra"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "run",
		Short: "Backfills aliases",
		Args:  cobra.ExactArgs(1),
		Run:   run,
	}

	rootCmd.Flags().StringSlice("dates", []string{"2025-12-11"}, "query param in leagues endpoint of provider api")

	if err := rootCmd.Execute(); err != nil {
		panic(err)
	}
}

func run(cmd *cobra.Command, _ []string) {
	dates, err := cmd.Flags().GetStringSlice("dates")
	if err != nil {
		panic(err)
	}

	if len(dates) == 0 {
		panic(errors.New("dates param cannot be empty"))
	}

	parsedDates := make([]time.Time, 0, len(dates))
	for _, date := range dates {
		parsed, err := time.Parse(time.DateOnly, date)
		if err != nil {
			panic(err)
		}
		parsedDates = append(parsedDates, parsed)
	}

	cfg := config.Parse[config.BackfillAliases]()

	logger := loggerinternal.SetupLogger()

	httpClient := http.Client{}

	db := postgres.EstablishDatabaseConnection(cfg.PG)

	aliasRepository := repository.NewAliasRepository(db)
	providerTeamRepository := repository.NewProviderTeamRepository(db)

	signatureProvider := fotmob.NewSignatureProvider(&httpClient, logger, cfg.Fotmob)
	fotmobClient := fotmob.NewFotmobClient(&httpClient, logger, cfg.Fotmob, signatureProvider)

	backfillAliasesService := alias.NewBackfillAliasesService(aliasRepository, providerTeamRepository, fotmobClient, logger)

	ctx := context.Background()

	err = backfillAliasesService.Backfill(ctx, parsedDates)
	if err != nil {
		panic(err)
	}
}
