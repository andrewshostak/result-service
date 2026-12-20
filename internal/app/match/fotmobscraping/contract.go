package fotmobscraping

import (
	"context"

	"github.com/andrewshostak/result-service/internal/app/models"
)

type TeamFixturesGetter interface {
	GetTeamFixtures(ctx context.Context, teamID string) ([]models.ProviderAPIMatch, error)
}
