package fotmob

import (
	"context"
	"time"

	"github.com/andrewshostak/result-service/internal/app/models"
)

type MatchesGetter interface {
	GetMatches(ctx context.Context, date time.Time) ([]models.ProviderAPIMatch, error)
}
