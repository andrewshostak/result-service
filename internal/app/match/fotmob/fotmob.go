package fotmob

import (
	"context"
	"fmt"
	"time"

	"github.com/andrewshostak/result-service/internal/app/match"
	"github.com/andrewshostak/result-service/internal/app/models"
)

type Service struct {
	client MatchesGetter
}

func NewService(client MatchesGetter) *Service {
	return &Service{client: client}
}

func (s *Service) Name() string {
	return "fotmob"
}

// FindMatch fetches matches on startsAt's date and returns the one played between the two teams.
func (s *Service) FindMatch(ctx context.Context, homeProviderTeamID, awayProviderTeamID string, startsAt time.Time) (*models.ProviderAPIMatch, error) {
	matches, err := s.client.GetMatches(ctx, startsAt)
	if err != nil {
		return nil, fmt.Errorf("failed to get matches: %w", err)
	}

	for _, m := range matches {
		if m.HomeID == homeProviderTeamID && m.AwayID == awayProviderTeamID {
			return &m, nil
		}
	}

	return nil, match.ErrMatchNotFound
}

// GetMatch fetches matches on startsAt's date and returns the one matching providerMatchID.
func (s *Service) GetMatch(ctx context.Context, providerMatchID, homeProviderTeamID string, startsAt time.Time) (*models.ProviderAPIMatch, error) {
	matches, err := s.client.GetMatches(ctx, startsAt)
	if err != nil {
		return nil, fmt.Errorf("failed to get matches: %w", err)
	}

	for _, m := range matches {
		if fmt.Sprintf("%d", m.ID) == providerMatchID {
			return &m, nil
		}
	}

	return nil, match.ErrMatchNotFound
}
