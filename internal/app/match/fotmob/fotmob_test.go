package fotmob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/andrewshostak/result-service/internal/app/match"
	"github.com/andrewshostak/result-service/internal/app/match/fotmob"
	"github.com/andrewshostak/result-service/internal/app/match/fotmob/mocks"
	"github.com/andrewshostak/result-service/internal/app/models"
	"github.com/andrewshostak/result-service/testutils"
	"github.com/stretchr/testify/assert"
)

func TestService_FindMatch(t *testing.T) {
	ctx := context.Background()
	startsAt := time.Date(2026, time.December, 19, 17, 30, 0, 0, time.UTC)

	homeProviderTeamID, awayProviderTeamID, otherProviderTeamID := "100", "200", "300"

	wrongOpponent := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID = homeProviderTeamID, otherProviderTeamID
	})
	theMatch := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID = homeProviderTeamID, awayProviderTeamID
	})
	swapped := testutils.FakeProviderAPIMatch(func(m *models.ProviderAPIMatch) {
		m.HomeID, m.AwayID = awayProviderTeamID, homeProviderTeamID
	})

	tests := []struct {
		name          string
		client        func(t *testing.T) *mocks.MatchesGetter
		result        *models.ProviderAPIMatch
		expectedError error
	}{
		{
			name: "it returns the match played between the two teams",
			client: func(t *testing.T) *mocks.MatchesGetter {
				t.Helper()
				m := mocks.NewMatchesGetter(t)
				m.On("GetMatches", ctx, startsAt).Return([]models.ProviderAPIMatch{wrongOpponent, theMatch}, nil).Once()
				return m
			},
			result: &theMatch,
		},
		{
			name: "it ignores a match where home and away are swapped",
			client: func(t *testing.T) *mocks.MatchesGetter {
				t.Helper()
				m := mocks.NewMatchesGetter(t)
				m.On("GetMatches", ctx, startsAt).Return([]models.ProviderAPIMatch{swapped}, nil).Once()
				return m
			},
			expectedError: match.ErrMatchNotFound,
		},
		{
			name: "it returns ErrMatchNotFound when there is no match between the two teams",
			client: func(t *testing.T) *mocks.MatchesGetter {
				t.Helper()
				m := mocks.NewMatchesGetter(t)
				m.On("GetMatches", ctx, startsAt).Return([]models.ProviderAPIMatch{wrongOpponent}, nil).Once()
				return m
			},
			expectedError: match.ErrMatchNotFound,
		},
		{
			name: "it returns a wrapped error when the client fails",
			client: func(t *testing.T) *mocks.MatchesGetter {
				t.Helper()
				m := mocks.NewMatchesGetter(t)
				m.On("GetMatches", ctx, startsAt).Return(nil, errors.New("some error")).Once()
				return m
			},
			expectedError: errors.New("failed to get matches: some error"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := fotmob.NewService(tt.client(t))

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
		client          func(t *testing.T) *mocks.MatchesGetter
		result          *models.ProviderAPIMatch
		expectedError   error
	}{
		{
			name:            "it returns the match matching the provider match id",
			providerMatchID: "5795571",
			client: func(t *testing.T) *mocks.MatchesGetter {
				t.Helper()
				m := mocks.NewMatchesGetter(t)
				m.On("GetMatches", ctx, startsAt).Return([]models.ProviderAPIMatch{other, theMatch}, nil).Once()
				return m
			},
			result: &theMatch,
		},
		{
			name:            "it returns ErrMatchNotFound when no match matches the provider match id",
			providerMatchID: "1",
			client: func(t *testing.T) *mocks.MatchesGetter {
				t.Helper()
				m := mocks.NewMatchesGetter(t)
				m.On("GetMatches", ctx, startsAt).Return([]models.ProviderAPIMatch{other}, nil).Once()
				return m
			},
			expectedError: match.ErrMatchNotFound,
		},
		{
			name:            "it returns a wrapped error when the client fails",
			providerMatchID: "5795571",
			client: func(t *testing.T) *mocks.MatchesGetter {
				t.Helper()
				m := mocks.NewMatchesGetter(t)
				m.On("GetMatches", ctx, startsAt).Return(nil, errors.New("some error")).Once()
				return m
			},
			expectedError: errors.New("failed to get matches: some error"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := fotmob.NewService(tt.client(t))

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
	service := fotmob.NewService(nil)

	assert.Equal(t, "fotmob", service.Name())
}
