package fotmob

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/andrewshostak/result-service/internal/app/models"
)

var ErrMatchNotFound = errors.New("match not found")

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

	for _, match := range matches {
		if match.HomeID == homeProviderTeamID && match.AwayID == awayProviderTeamID {
			return &match, nil
		}
	}

	return nil, ErrMatchNotFound
}

// GetMatch fetches matches on startsAt's date and returns the one matching providerMatchID.
func (s *Service) GetMatch(ctx context.Context, providerMatchID, homeProviderTeamID string, startsAt time.Time) (*models.ProviderAPIMatch, error) {
	matches, err := s.client.GetMatches(ctx, startsAt)
	if err != nil {
		return nil, fmt.Errorf("failed to get matches: %w", err)
	}

	for _, match := range matches {
		if fmt.Sprintf("%d", match.ID) == providerMatchID {
			return &match, nil
		}
	}

	return nil, ErrMatchNotFound
}
