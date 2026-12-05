package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/adapters/http/server/handler"
	"github.com/andrewshostak/result-service/internal/infra/http/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
)

type Handlers struct {
	MatchHandler        *handler.MatchHandler
	SubscriptionHandler *handler.SubscriptionHandler
	AliasHandler        *handler.AliasHandler
	TriggerHandler      *handler.TriggerHandler
}

func NewServer(cfg config.Server, googleTokenValidator middleware.GoogleTokenValidator, handlers Handlers, logger *zerolog.Logger) (http.Handler, error) {
	r := gin.New()
	r.Use(middleware.ErrorLogger(logger))
	r.Use(middleware.Recovery())

	registerRoutes(r, cfg, googleTokenValidator, handlers)

	return http.TimeoutHandler(r, cfg.App.Timeout, "timeout"), nil
}

// Serve derives shutdownCtx from context.Background(), not ctx, since ctx is already cancelled by the time Shutdown runs.
func Serve(ctx context.Context, handler http.Handler, addr string, shutdownTimeout time.Duration, logger *zerolog.Logger) error {
	httpServer := &http.Server{
		Addr:    addr,
		Handler: handler,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout) // shutdownTimeout should leave margin under the platform's SIGTERM-to-SIGKILL grace period
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error().Err(err).Msg("graceful shutdown deadline exceeded, forcing close")
		return httpServer.Close()
	}

	return nil
}

func registerRoutes(r *gin.Engine, cfg config.Server, googleTokenValidator middleware.GoogleTokenValidator, handlers Handlers) {
	v1 := r.Group("/v1")
	apiKey := v1.Group("").
		Use(middleware.APIKeyAuth(cfg.App.HashedAPIKeys, cfg.App.SecretKey))

	googleAuth := v1.Group("").
		Use(middleware.ValidateGoogleAuth(googleTokenValidator, cfg.GoogleCloud.TargetURL))

	apiKey.POST("/matches", handlers.MatchHandler.Create)
	apiKey.POST("/subscriptions", handlers.SubscriptionHandler.Create)
	apiKey.DELETE("/subscriptions", handlers.SubscriptionHandler.Delete)
	apiKey.GET("/aliases", handlers.AliasHandler.Search)

	// old paths are kept so in-flight Cloud Tasks scheduled before the rename keep resolving; new tasks are created with the paths below
	// TODO: remove these two old routes after 2026-12-10, once no scheduled Cloud Tasks still reference them
	googleAuth.POST("/triggers/provider_result_check", handlers.TriggerHandler.CheckProviderMatchResult)
	googleAuth.POST("/triggers/subscriber_notification", handlers.TriggerHandler.NotifySubscriber)
	googleAuth.POST("/triggers/provider-result-checks", handlers.TriggerHandler.CheckProviderMatchResult)
	googleAuth.POST("/triggers/subscriber-notifications", handlers.TriggerHandler.NotifySubscriber)
}
