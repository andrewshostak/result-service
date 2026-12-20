package fotmobscraping

import (
	"context"
	"fmt"
	"time"

	"github.com/andrewshostak/result-service/internal/app/match"
	"github.com/andrewshostak/result-service/internal/app/models"
)

const dateLayout = "2006-01-02"

type Service struct {
	client TeamFixturesGetter
}

func NewService(client TeamFixturesGetter) *Service {
	return &Service{client: client}
}

func (s *Service) Name() string {
	return "fotmob_scraping"
}

// FindMatch picks the closest unfinished fixture against awayProviderTeamID to startsAt.
func (s *Service) FindMatch(ctx context.Context, homeProviderTeamID, awayProviderTeamID string, startsAt time.Time) (*models.ProviderAPIMatch, error) {
	fixtures, err := s.client.GetTeamFixtures(ctx, homeProviderTeamID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team fixtures: %w", err)
	}

	targetDate := startsAt.UTC().Format(dateLayout)

	var candidates []models.ProviderAPIMatch
	for _, fixture := range fixtures {
		if fixture.HomeID != homeProviderTeamID || fixture.AwayID != awayProviderTeamID {
			continue
		}
		if fixture.Status == models.StatusMatchFinished || fixture.Status == models.StatusMatchCancelled {
			continue
		}
		if fixture.Time.UTC().Format(dateLayout) == targetDate {
			return &fixture, nil
		}
		candidates = append(candidates, fixture)
	}

	if len(candidates) == 0 {
		return nil, match.ErrMatchNotFound
	}

	nearest := candidates[0]
	for _, candidate := range candidates[1:] {
		if candidate.Time.Sub(startsAt).Abs() < nearest.Time.Sub(startsAt).Abs() {
			nearest = candidate
		}
	}

	return &nearest, nil
}

// GetMatch fetches the home team's fixtures and returns the one matching providerMatchID.
func (s *Service) GetMatch(ctx context.Context, providerMatchID, homeProviderTeamID string, startsAt time.Time) (*models.ProviderAPIMatch, error) {
	fixtures, err := s.client.GetTeamFixtures(ctx, homeProviderTeamID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team fixtures: %w", err)
	}

	for _, fixture := range fixtures {
		if fmt.Sprintf("%d", fixture.ID) == providerMatchID {
			return &fixture, nil
		}
	}

	return nil, match.ErrMatchNotFound
}
