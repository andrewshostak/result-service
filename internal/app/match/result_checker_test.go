package match_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/app/match"
	"github.com/andrewshostak/result-service/internal/app/match/mocks"
	"github.com/andrewshostak/result-service/internal/app/models"
	loggerinternal "github.com/andrewshostak/result-service/internal/infra/logger"
	"github.com/andrewshostak/result-service/testutils"
	"github.com/brianvoe/gofakeit/v6"
	"github.com/stretchr/testify/assert"
)

func TestResultCheckerService_CheckProviderMatchResult(t *testing.T) {
	pollingInterval := 15 * time.Minute
	pollingFirstAttemptDelay := 115 * time.Minute

	ctx := context.Background()
	unexpectedErr := errors.New("unexpected error")
	matchID := uint(gofakeit.Uint8())
	homeTeamID := uint(gofakeit.Uint8())
	providerMatchID := uint(gofakeit.Uint8())
	providerAPIMatchID := uint(gofakeit.Uint32())
	startsAt := time.Now().Add(2 * time.Hour)

	providerTeamID := strconv.Itoa(int(gofakeit.Uint32()))
	providerTeam := models.ProviderTeam{TeamID: homeTeamID, Provider: "fotmob", ProviderTeamID: providerTeamID}

	providerMatch := testutils.FakeProviderMatch(func(r *models.ProviderMatch) {
		r.ID = providerMatchID
		r.MatchID = matchID
		r.Provider = "fotmob"
		r.ProviderMatchID = fmt.Sprintf("%d", providerAPIMatchID)
		r.StartsAt = startsAt
	})

	scheduledMatch := testutils.FakeMatch(func(r *models.Match) {
		r.ID = matchID
		r.HomeTeamID = homeTeamID
		r.ResultStatus = models.Scheduled
		r.StartsAt = startsAt
	})

	checkResultTask := models.CheckResultTask{ProviderMatchID: &providerMatchID, AttemptNumber: 1}
	maxRetriesCheckResultTask := models.CheckResultTask{ProviderMatchID: &providerMatchID, AttemptNumber: 100}

	providerAPIMatch := testutils.FakeProviderAPIMatch(func(r *models.ProviderAPIMatch) {
		r.ID = providerAPIMatchID
	})

	providerAPIMatchFinished := providerAPIMatch
	providerAPIMatchFinished.Status = models.StatusMatchFinished

	providerAPIMatchInProgress := providerAPIMatch
	providerAPIMatchInProgress.Status = models.StatusMatchInProgress

	providerAPIMatchCancelled := providerAPIMatch
	providerAPIMatchCancelled.Status = models.StatusMatchCancelled

	clientTask := testutils.FakeTask()
	repositorySubscription := testutils.FakeSubscription()

	expectedProviderMatchFinished := providerAPIMatchFinished.ToProviderMatch(matchID, "fotmob")
	expectedProviderMatchInProgress := providerAPIMatchInProgress.ToProviderMatch(matchID, "fotmob")
	expectedProviderMatchCancelled := providerAPIMatchCancelled.ToProviderMatch(matchID, "fotmob")

	expectedProviderMatchNotFound := providerMatch
	expectedProviderMatchNotFound.Status = models.StatusMatchUnknown

	tests := []struct {
		name                      string
		input                     uint
		expectedErr               error
		matchRepository           func(t *testing.T) *mocks.MatchRepository
		providerTeamRepository    func(t *testing.T) *mocks.ProviderTeamRepository
		providerMatchRepository   func(t *testing.T) *mocks.ProviderMatchRepository
		checkResultTaskRepository func(t *testing.T) *mocks.CheckResultTaskRepository
		subscriptionRepository    func(t *testing.T) *mocks.SubscriptionRepository
		matchProvider             func(t *testing.T) *mocks.MatchProvider
		taskClient                func(t *testing.T) *mocks.TaskClient
	}{
		{
			name:  "it returns an error when provider match retrieval fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(nil, unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to get provider match by id: %w", unexpectedErr),
		},
		{
			name:  "success - it doesn't proceed when match status is not scheduled",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				notScheduledMatch := scheduledMatch
				notScheduledMatch.ResultStatus = models.NotScheduled
				m.On("One", ctx, models.Match{ID: matchID}).Return(&notScheduledMatch, nil).Once()
				return m
			},
		},
		{
			name:  "it returns an error when match retrieval from provider api fails and match update fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.APIError}).Return(nil, unexpectedErr).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(nil, unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to get match from provider api for match %d (provider match %d): %w", matchID, providerMatchID, unexpectedErr),
		},
		{
			name:  "it returns an error when match retrieval from provider api fails and match update succeeds",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				updatedMatch := scheduledMatch
				updatedMatch.ResultStatus = models.APIError
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.APIError}).Return(&updatedMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(nil, unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to get match from provider api for match %d (provider match %d): %w", matchID, providerMatchID, unexpectedErr),
		},
		{
			name:  "it returns an error when no provider is registered under the provider match's provider name",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.APIError}).Return(&models.Match{}, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("other-provider").Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to get match from provider api for match %d (provider match %d): %w", matchID, providerMatchID, fmt.Errorf("no registered provider named fotmob")),
		},
		{
			name:  "it returns an error when provider team is not found",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.APIError}).Return(&models.Match{}, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(nil, unexpectedErr).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to get match from provider api for match %d (provider match %d): %w", matchID, providerMatchID, fmt.Errorf("provider team for home team id %d not found: %w", homeTeamID, unexpectedErr)),
		},
		{
			name:  "it returns an error when provider match saving fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(nil, unexpectedErr).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchFinished, nil).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to save provider match with id %d and match id %d: %w", providerAPIMatchID, matchID, unexpectedErr),
		},
		{
			name:  "it returns an error when provider api match is not found and provider match saving fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchNotFound).Return(nil, unexpectedErr).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(nil, match.ErrMatchNotFound).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to update provider match: %w", unexpectedErr),
		},
		{
			name:  "it returns an error when provider api match is not found and match update fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchNotFound).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.Cancelled}).Return(nil, unexpectedErr).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(nil, match.ErrMatchNotFound).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to update match: %w", unexpectedErr),
		},
		{
			name:  "success - it cancels the match when the provider's match is not found",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchNotFound).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.Cancelled}).Return(&models.Match{}, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(nil, match.ErrMatchNotFound).Once()
				return m
			},
		},
		{
			name:  "it returns an error when provider match status is unexpected and update fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchCancelled).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.Cancelled}).Return(nil, unexpectedErr).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchCancelled, nil).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to update result status of match: %w", unexpectedErr),
		},
		{
			name:  "success - it cancels the match when provider match status is unexpected",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchCancelled).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.Cancelled}).Return(&models.Match{}, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchCancelled, nil).Once()
				return m
			},
		},
		{
			name:  "it returns an error when provider match status is in progress and check result task does not exist",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchInProgress, nil).Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(nil, models.NewResourceNotFoundError(errors.New("not found"))).Once()
				return m
			},
			expectedErr: errors.New("match relation result check task doesn't exist"),
		},
		{
			name:  "it returns an error when max retries limit reached and match result status update fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.Cancelled}).Return(nil, unexpectedErr).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchInProgress, nil).Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(&maxRetriesCheckResultTask, nil).Once()
				return m
			},
			expectedErr: unexpectedErr,
		},
		{
			name:  "it returns nil when max retries are reached",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.Cancelled}).Return(&models.Match{}, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchInProgress, nil).Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(&maxRetriesCheckResultTask, nil).Once()
				return m
			},
		},
		{
			name:  "it returns an error when provider match status is in progress and task re-scheduling fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.SchedulingError}).Return(&models.Match{}, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchInProgress, nil).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("EnsureProviderResultCheckScheduled", ctx, providerMatchID, checkResultTask.AttemptNumber+1, providerAPIMatchInProgress.Time.Add(pollingFirstAttemptDelay).Add(pollingInterval)).
					Return(nil, unexpectedErr).
					Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(&checkResultTask, nil).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to re-schedule result check task for match %d (provider match %d, attempt %d, scheduled at %s): %w", matchID, providerMatchID, checkResultTask.AttemptNumber+1, providerAPIMatchInProgress.Time.Add(pollingFirstAttemptDelay).Add(pollingInterval), unexpectedErr),
		},
		{
			name:  "it returns an error when provider match status is in progress and task re-scheduling fails and match status update fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.SchedulingError}).Return(nil, unexpectedErr).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchInProgress, nil).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("EnsureProviderResultCheckScheduled", ctx, providerMatchID, checkResultTask.AttemptNumber+1, providerAPIMatchInProgress.Time.Add(pollingFirstAttemptDelay).Add(pollingInterval)).
					Return(nil, unexpectedErr).
					Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(&checkResultTask, nil).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to re-schedule result check task for match %d (provider match %d, attempt %d, scheduled at %s): %w", matchID, providerMatchID, checkResultTask.AttemptNumber+1, providerAPIMatchInProgress.Time.Add(pollingFirstAttemptDelay).Add(pollingInterval), unexpectedErr),
		},
		{
			name:  "it returns an error when provider match status is in progress and rescheduled task saving fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchInProgress, nil).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("EnsureProviderResultCheckScheduled", ctx, providerMatchID, checkResultTask.AttemptNumber+1, providerAPIMatchInProgress.Time.Add(pollingFirstAttemptDelay).Add(pollingInterval)).
					Return(&clientTask, nil).
					Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(&checkResultTask, nil).Once()
				m.On("Save", ctx, models.CheckResultTask{
					ProviderMatchID: &providerMatchID,
					Name:            clientTask.Name,
					AttemptNumber:   checkResultTask.AttemptNumber + 1,
					ExecuteAt:       clientTask.ExecuteAt,
				}).Return(nil, unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to update result check task: %w", unexpectedErr),
		},
		{
			name:  "success - it reschedules the task when provider match is in progress",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchInProgress, nil).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("EnsureProviderResultCheckScheduled", ctx, providerMatchID, uint(2), providerAPIMatchInProgress.Time.Add(pollingFirstAttemptDelay).Add(pollingInterval)).
					Return(&clientTask, nil).
					Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(&checkResultTask, nil).Once()
				m.On("Save", ctx, models.CheckResultTask{
					ProviderMatchID: &providerMatchID,
					Name:            clientTask.Name,
					AttemptNumber:   2,
					ExecuteAt:       clientTask.ExecuteAt,
				}).Return(&models.CheckResultTask{}, nil).Once()
				return m
			},
		},
		{
			name:  "success - it reschedules the task when match status is scheduling_error",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				schedulingErrorMatch := scheduledMatch
				schedulingErrorMatch.ResultStatus = models.SchedulingError
				m.On("One", ctx, models.Match{ID: matchID}).Return(&schedulingErrorMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchInProgress, nil).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("EnsureProviderResultCheckScheduled", ctx, providerMatchID, uint(2), providerAPIMatchInProgress.Time.Add(pollingFirstAttemptDelay).Add(pollingInterval)).
					Return(&clientTask, nil).
					Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(&checkResultTask, nil).Once()
				m.On("Save", ctx, models.CheckResultTask{
					ProviderMatchID: &providerMatchID,
					Name:            clientTask.Name,
					AttemptNumber:   2,
					ExecuteAt:       clientTask.ExecuteAt,
				}).Return(&models.CheckResultTask{}, nil).Once()
				return m
			},
		},
		{
			name:  "it returns an error when provider match status is finished and subscriptions retrieval fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchFinished, nil).Once()
				return m
			},
			subscriptionRepository: func(t *testing.T) *mocks.SubscriptionRepository {
				t.Helper()
				m := mocks.NewSubscriptionRepository(t)
				m.On("ListByMatchAndStatus", ctx, matchID, models.PendingSub).Return(nil, unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to get subscriptions: %w", unexpectedErr),
		},
		{
			name:  "it returns an error when provider match status is finished and match update fails after no subscriptions found",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.Received, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(nil, unexpectedErr).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchFinished, nil).Once()
				return m
			},
			subscriptionRepository: func(t *testing.T) *mocks.SubscriptionRepository {
				t.Helper()
				m := mocks.NewSubscriptionRepository(t)
				m.On("ListByMatchAndStatus", ctx, matchID, models.PendingSub).Return([]models.Subscription{}, nil).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to handle finished match: %w", unexpectedErr),
		},
		{
			name:  "it returns an error when provider match status is finished and creation of subscriber notifier task fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchFinished, nil).Once()
				return m
			},
			subscriptionRepository: func(t *testing.T) *mocks.SubscriptionRepository {
				t.Helper()
				m := mocks.NewSubscriptionRepository(t)
				m.On("ListByMatchAndStatus", ctx, matchID, models.PendingSub).Return([]models.Subscription{repositorySubscription}, nil).Once()
				m.On("Update", ctx, repositorySubscription.ID, models.Subscription{Status: models.SchedulingErrorSub}).Return(nil).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("ScheduleSubscriberNotification", ctx, repositorySubscription.ID).Return(unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to schedule subscriber notification for subscription %d: %w", repositorySubscription.ID, unexpectedErr),
		},
		{
			name:  "it returns an error when provider match status is finished and creation of subscriber notifier task fails and subscription update fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchFinished, nil).Once()
				return m
			},
			subscriptionRepository: func(t *testing.T) *mocks.SubscriptionRepository {
				t.Helper()
				m := mocks.NewSubscriptionRepository(t)
				m.On("ListByMatchAndStatus", ctx, matchID, models.PendingSub).Return([]models.Subscription{repositorySubscription}, nil).Once()
				m.On("Update", ctx, repositorySubscription.ID, models.Subscription{Status: models.SchedulingErrorSub}).Return(unexpectedErr).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("ScheduleSubscriberNotification", ctx, repositorySubscription.ID).Return(unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to schedule subscriber notification for subscription %d: %w", repositorySubscription.ID, unexpectedErr),
		},
		{
			name:  "success - it notifies subscribers and marks the match received when provider match is finished",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&models.ProviderMatch{}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&scheduledMatch, nil).Once()
				m.On("Update", ctx, matchID, models.Match{ResultStatus: models.Received, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(&models.Match{}, nil).Once()
				return m
			},
			providerTeamRepository: func(t *testing.T) *mocks.ProviderTeamRepository {
				t.Helper()
				m := mocks.NewProviderTeamRepository(t)
				m.On("FindByTeamAndProvider", ctx, homeTeamID, "fotmob").Return(&providerTeam, nil).Once()
				return m
			},
			matchProvider: func(t *testing.T) *mocks.MatchProvider {
				t.Helper()
				m := mocks.NewMatchProvider(t)
				m.On("Name").Return("fotmob").Once()
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchFinished, nil).Once()
				return m
			},
			subscriptionRepository: func(t *testing.T) *mocks.SubscriptionRepository {
				t.Helper()
				m := mocks.NewSubscriptionRepository(t)
				m.On("ListByMatchAndStatus", ctx, matchID, models.PendingSub).Return([]models.Subscription{repositorySubscription}, nil).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("ScheduleSubscriberNotification", ctx, repositorySubscription.ID).Return(nil).Once()
				return m
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var matchRepository *mocks.MatchRepository
			if tt.matchRepository != nil {
				matchRepository = tt.matchRepository(t)
			}

			var providerTeamRepository *mocks.ProviderTeamRepository
			if tt.providerTeamRepository != nil {
				providerTeamRepository = tt.providerTeamRepository(t)
			}

			var matchProviders []match.MatchProvider
			if tt.matchProvider != nil {
				matchProviders = []match.MatchProvider{tt.matchProvider(t)}
			}

			var providerMatchRepository *mocks.ProviderMatchRepository
			if tt.providerMatchRepository != nil {
				providerMatchRepository = tt.providerMatchRepository(t)
			}

			var checkResultTaskRepository *mocks.CheckResultTaskRepository
			if tt.checkResultTaskRepository != nil {
				checkResultTaskRepository = tt.checkResultTaskRepository(t)
			}

			var taskClient *mocks.TaskClient
			if tt.taskClient != nil {
				taskClient = tt.taskClient(t)
			}

			var subscriptionRepository *mocks.SubscriptionRepository
			if tt.subscriptionRepository != nil {
				subscriptionRepository = tt.subscriptionRepository(t)
			}

			logger := loggerinternal.SetupLogger()

			cfg := config.ResultCheck{
				MaxRetries:        75,
				Interval:          pollingInterval,
				FirstAttemptDelay: pollingFirstAttemptDelay,
			}

			rcs := match.NewResultCheckerService(
				cfg,
				matchRepository,
				providerTeamRepository,
				providerMatchRepository,
				subscriptionRepository,
				checkResultTaskRepository,
				taskClient,
				matchProviders,
				logger,
			)

			err := rcs.CheckProviderMatchResult(ctx, tt.input)
			if tt.expectedErr != nil {
				assert.ErrorContains(t, err, tt.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
