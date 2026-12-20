package fotmobscraping_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/andrewshostak/result-service/internal/app/match"
	"github.com/andrewshostak/result-service/internal/app/match/fotmobscraping"
	"github.com/andrewshostak/result-service/internal/app/match/fotmobscraping/mocks"
	"github.com/andrewshostak/result-service/internal/app/models"
	"github.com/andrewshostak/result-service/testutils"
	"github.com/stretchr/testify/assert"
)

func TestService_FindMatch(t *testing.T) {
	ctx := context.Background()
	startsAt := time.Date(2026, time.December, 19, 17, 30, 0, 0, time.UTC)

	homeProviderTeamID, awayProviderTeamID, otherProviderTeamID := "100", "200", "300"

	finished := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID, m.Status = homeProviderTeamID, awayProviderTeamID, models.StatusMatchFinished
		m.Time = startsAt.AddDate(0, -3, 0)
	})
	cancelled := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID, m.Status = homeProviderTeamID, awayProviderTeamID, models.StatusMatchCancelled
		m.Time = startsAt.AddDate(0, 2, 0)
	})
	wrongOpponent := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID, m.Status = homeProviderTeamID, otherProviderTeamID, models.StatusMatchNotStarted
		m.Time = startsAt
	})
	exactMatch := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID, m.Status = homeProviderTeamID, awayProviderTeamID, models.StatusMatchNotStarted
		m.Time = startsAt.Add(2 * time.Hour)
	})
	swapped := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID, m.Status = awayProviderTeamID, homeProviderTeamID, models.StatusMatchNotStarted
		m.Time = startsAt
	})
	farther := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID, m.Status = homeProviderTeamID, awayProviderTeamID, models.StatusMatchNotStarted
		m.Time = startsAt.AddDate(0, 0, 10)
	})
	closer := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID, m.Status = homeProviderTeamID, awayProviderTeamID, models.StatusMatchInProgress
		m.Time = startsAt.AddDate(0, 0, -3)
	})
	allSettled := []models.ProviderAPIMatch{
		testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
			m.HomeID, m.AwayID, m.Status = homeProviderTeamID, awayProviderTeamID, models.StatusMatchFinished
		}),
		testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
			m.HomeID, m.AwayID, m.Status = homeProviderTeamID, awayProviderTeamID, models.StatusMatchCancelled
		}),
	}

	tests := []struct {
		name          string
		client        func(t *testing.T) *mocks.TeamFixturesGetter
		result        *models.ProviderAPIMatch
		expectedError error
	}{
		{
			name: "it picks the candidate with the matching date, ignoring finished and cancelled ones",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return([]models.ProviderAPIMatch{finished, cancelled, wrongOpponent, exactMatch}, nil).Once()
				return m
			},
			result: &exactMatch,
		},
		{
			name: "it ignores a fixture where home and away are swapped",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return([]models.ProviderAPIMatch{swapped}, nil).Once()
				return m
			},
			expectedError: match.ErrMatchNotFound,
		},
		{
			name: "it picks the closest candidate in time when none matches the exact date",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return([]models.ProviderAPIMatch{farther, closer}, nil).Once()
				return m
			},
			result: &closer,
		},
		{
			name: "it returns ErrMatchNotFound when there is no fixture against that opponent",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return([]models.ProviderAPIMatch{wrongOpponent}, nil).Once()
				return m
			},
			expectedError: match.ErrMatchNotFound,
		},
		{
			name: "it returns ErrMatchNotFound when every fixture against that opponent is finished or cancelled",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return(allSettled, nil).Once()
				return m
			},
			expectedError: match.ErrMatchNotFound,
		},
		{
			name: "it returns a wrapped error when the client fails",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return(nil, errors.New("some error")).Once()
				return m
			},
			expectedError: errors.New("failed to get team fixtures: some error"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := fotmobscraping.NewService(tt.client(t))

			result, err := service.FindMatch(ctx, homeProviderTeamID, awayProviderTeamID, startsAt)

			if tt.expectedError != nil {
				assert.EqualError(t, err, tt.expectedError.Error())
				assert.Nil(t, result)
				return
			}

			assert.NoError(t, err)
			assert.Equal(t, tt.result, result)
		})
	}
}

func TestService_GetMatch(t *testing.T) {
	ctx := context.Background()
	startsAt := time.Date(2026, time.December, 19, 17, 30, 0, 0, time.UTC)
	homeProviderTeamID := "100"

	other := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) { m.ID = 6099335 })
	theMatch := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) { m.ID = 5795571 })

	tests := []struct {
		name            string
		providerMatchID string
		client          func(t *testing.T) *mocks.TeamFixturesGetter
		result          *models.ProviderAPIMatch
		expectedError   error
	}{
		{
			name:            "it returns the fixture matching the provider match id",
			providerMatchID: "5795571",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return([]models.ProviderAPIMatch{other, theMatch}, nil).Once()
				return m
			},
			result: &theMatch,
		},
		{
			name:            "it returns ErrMatchNotFound when no fixture matches the provider match id",
			providerMatchID: "1",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return([]models.ProviderAPIMatch{other}, nil).Once()
				return m
			},
			expectedError: match.ErrMatchNotFound,
		},
		{
			name:            "it returns a wrapped error when the client fails",
			providerMatchID: "5795571",
			client: func(t *testing.T) *mocks.TeamFixturesGetter {
				t.Helper()
				m := mocks.NewTeamFixturesGetter(t)
				m.On("GetTeamFixtures", ctx, homeProviderTeamID).Return(nil, errors.New("some error")).Once()
				return m
			},
			expectedError: errors.New("failed to get team fixtures: some error"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := fotmobscraping.NewService(tt.client(t))

			result, err := service.GetMatch(ctx, tt.providerMatchID, homeProviderTeamID, startsAt)

			if tt.expectedError != nil {
				assert.EqualError(t, err, tt.expectedError.Error())
				assert.Nil(t, result)
				return
			}

			assert.NoError(t, err)
			assert.Equal(t, tt.result, result)
		})
	}
}

func TestService_Name(t *testing.T) {
	service := fotmobscraping.NewService(nil)

	assert.Equal(t, "fotmob_scraping", service.Name())
}
