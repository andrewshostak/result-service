package main

import (
	"context"
	"fmt"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/adapters/repository"
	"github.com/andrewshostak/result-service/internal/infra/crypto"
	loggerinternal "github.com/andrewshostak/result-service/internal/infra/logger"
	"github.com/andrewshostak/result-service/internal/infra/postgres"
	"github.com/spf13/cobra"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "run",
		Short: "Encrypts plaintext subscription keys in place. Idempotent, safe to re-run.",
		Run:   run,
	}

	if err := rootCmd.Execute(); err != nil {
		panic(err)
	}
}

func run(_ *cobra.Command, _ []string) {
	cfg := config.Parse[config.EncryptSubscriptionKeys]()

	logger := loggerinternal.SetupLogger()

	cipher := crypto.NewCipher(cfg.App.EncryptionKey)

	db := postgres.EstablishDatabaseConnection(cfg.PG)

	ctx := context.Background()

	var subscriptions []repository.Subscription
	if result := db.WithContext(ctx).Find(&subscriptions); result.Error != nil {
		panic(fmt.Errorf("failed to list subscriptions: %w", result.Error))
	}

	var migrated, skipped, failed int
	for _, sub := range subscriptions {
		if _, err := cipher.Decrypt(sub.Key); err == nil {
			skipped++
			continue
		}

		encrypted, err := cipher.Encrypt(sub.Key)
		if err != nil {
			logger.Error().Uint("id", sub.ID).Err(err).Msg("failed to encrypt subscription key")
			failed++
			continue
		}

		result := db.WithContext(ctx).Model(&repository.Subscription{}).Where("id = ?", sub.ID).Update("key", encrypted)
		if result.Error != nil {
			logger.Error().Uint("id", sub.ID).Err(result.Error).Msg("failed to update subscription key")
			failed++
			continue
		}

		migrated++
	}

	logger.Info().
		Int("migrated", migrated).
		Int("skipped_already_encrypted", skipped).
		Int("failed", failed).
		Msg("encrypt-subscription-keys finished")
}
