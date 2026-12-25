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
	"github.com/stretchr/testify/mock"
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
		r.Status = models.StatusMatchInProgress
	})

	pendingMatch := testutils.FakeMatch(func(r *models.Match) {
		r.ID = matchID
		r.HomeTeamID = homeTeamID
		r.ResultStatus = models.Pending
		r.StartsAt = startsAt
	})

	providerAPIMatch := testutils.FakeProviderAPIMatch(func(r *models.ProviderAPIMatch) {
		r.ID = providerAPIMatchID
	})

	providerAPIMatchFinished := providerAPIMatch
	providerAPIMatchFinished.Status = models.StatusMatchFinished

	providerAPIMatchInProgress := providerAPIMatch
	providerAPIMatchInProgress.Status = models.StatusMatchInProgress

	checkResultTask := models.CheckResultTask{ProviderMatchID: &providerMatchID, AttemptNumber: 1, ExecuteAt: providerAPIMatchInProgress.Time.Add(pollingFirstAttemptDelay)}
	maxRetriesCheckResultTask := models.CheckResultTask{ProviderMatchID: &providerMatchID, AttemptNumber: 100}

	providerAPIMatchCancelled := providerAPIMatch
	providerAPIMatchCancelled.Status = models.StatusMatchCancelled

	providerAPIMatchNotStarted := providerAPIMatch
	providerAPIMatchNotStarted.Status = models.StatusMatchNotStarted

	clientTask := testutils.FakeTask()
	repositorySubscription := testutils.FakeSubscription()

	expectedProviderMatchFinished := providerAPIMatchFinished.ToProviderMatch(matchID, "fotmob")
	expectedProviderMatchInProgress := providerAPIMatchInProgress.ToProviderMatch(matchID, "fotmob")
	expectedProviderMatchCancelled := providerAPIMatchCancelled.ToProviderMatch(matchID, "fotmob")
	expectedProviderMatchNotStarted := providerAPIMatchNotStarted.ToProviderMatch(matchID, "fotmob")

	// What Save returns for each: the same data, but with the existing row's ID - CheckProviderMatchResult
	// now keeps using Save's return value afterwards, instead of the pre-call provider match.
	savedProviderMatchFinished := expectedProviderMatchFinished
	savedProviderMatchFinished.ID = providerMatchID
	savedProviderMatchInProgress := expectedProviderMatchInProgress
	savedProviderMatchInProgress.ID = providerMatchID
	savedProviderMatchCancelled := expectedProviderMatchCancelled
	savedProviderMatchCancelled.ID = providerMatchID
	savedProviderMatchNotStarted := expectedProviderMatchNotStarted
	savedProviderMatchNotStarted.ID = providerMatchID

	// Used when the provider match isn't found - marks it unknown.
	expectedProviderMatchUnknown := providerMatch
	expectedProviderMatchUnknown.Status = models.StatusMatchUnknown

	// Used when retries are exhausted - marks the freshly saved provider match unknown, not the
	// stale one from before this check's own provider call.
	expectedProviderMatchUnknownAfterRetries := savedProviderMatchInProgress
	expectedProviderMatchUnknownAfterRetries.Status = models.StatusMatchUnknown

	// Already has a final answer, so the entry point should skip calling the provider again.
	terminalProviderMatch := providerMatch
	terminalProviderMatch.Status = models.StatusMatchFinished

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
			name:  "it returns an error when match retrieval fails",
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
				m.On("One", ctx, models.Match{ID: matchID}).Return(nil, unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to get match by id: %w", unexpectedErr),
		},
		{
			name:  "success - it skips calling the provider when the provider match already has a final answer",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&terminalProviderMatch, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{terminalProviderMatch}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Resolved, HomeScore: &terminalProviderMatch.HomeScore, AwayScore: &terminalProviderMatch.AwayScore}).Return(true, nil).Once()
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
			// No providerTeamRepository/matchProvider/checkResultTaskRepository mocks - their absence asserts the provider was never called.
		},
		{
			name:  "success - it still notifies when the same resolved outcome was already recorded",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&savedProviderMatchFinished, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchFinished}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				alreadyResolvedMatch := pendingMatch
				alreadyResolvedMatch.ResultStatus = models.Resolved
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Resolved, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(false, nil).Once()
				m.On("One", ctx, models.Match{ID: matchID}).Return(&alreadyResolvedMatch, nil).Once()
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
		{
			name:  "it returns an error when match retrieval from provider api fails",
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
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("Save", ctx, expectedProviderMatchUnknown).Return(nil, unexpectedErr).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
			name:  "it returns an error when provider api match is not found and reconciling the match fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchUnknown).Return(&models.ProviderMatch{}, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchUnknown}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Exhausted}).Return(false, unexpectedErr).Once()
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
			expectedErr: fmt.Errorf("failed to reconcile match %d: %w", matchID, unexpectedErr),
		},
		{
			name:  "success - it marks the match exhausted when the provider's match is not found and no provider still has it",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchUnknown).Return(&models.ProviderMatch{}, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchUnknown}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Exhausted}).Return(true, nil).Once()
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
			name:  "success - it marks the match cancelled when provider match status is cancelled",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchCancelled).Return(&savedProviderMatchCancelled, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchCancelled}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Cancelled}).Return(true, nil).Once()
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
			name:  "success - it logs a disagreement when the match was already finalized differently",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchCancelled).Return(&savedProviderMatchCancelled, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchCancelled}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				alreadyResolvedMatch := pendingMatch
				alreadyResolvedMatch.ResultStatus = models.Resolved
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Cancelled}).Return(false, nil).Once()
				m.On("One", ctx, models.Match{ID: matchID}).Return(&alreadyResolvedMatch, nil).Once()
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
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&savedProviderMatchInProgress, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
			name:  "it returns an error when max retries limit reached and marking the provider match unknown fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&savedProviderMatchInProgress, nil).Once()
				m.On("Save", ctx, expectedProviderMatchUnknownAfterRetries).Return(nil, unexpectedErr).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
			expectedErr: fmt.Errorf("failed to mark provider match %d as unknown: %w", providerMatchID, unexpectedErr),
		},
		{
			name:  "it returns nil when max retries are reached and no other provider still has the match",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&savedProviderMatchInProgress, nil).Once()
				m.On("Save", ctx, expectedProviderMatchUnknownAfterRetries).Return(&models.ProviderMatch{}, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchUnknownAfterRetries}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Exhausted}).Return(true, nil).Once()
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
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&savedProviderMatchInProgress, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&savedProviderMatchInProgress, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("Save", ctx, expectedProviderMatchInProgress).Return(&savedProviderMatchInProgress, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchInProgress}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
			name:  "success - it reschedules off now, not kickoff, when the match hasn't started yet",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchNotStarted).Return(&savedProviderMatchNotStarted, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchNotStarted}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchNotStarted, nil).Once()
				return m
			},
			taskClient: func(t *testing.T) *mocks.TaskClient {
				t.Helper()
				m := mocks.NewTaskClient(t)
				m.On("EnsureProviderResultCheckScheduled", ctx, providerMatchID, uint(2), mock.MatchedBy(func(scheduleAt time.Time) bool {
					return scheduleAt.Sub(time.Now().Add(pollingFirstAttemptDelay)).Abs() < 5*time.Second
				})).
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
			name:  "it returns an error when provider match status is not started and check result task does not exist",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchNotStarted).Return(&savedProviderMatchNotStarted, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchNotStarted, nil).Once()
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
			name:  "it returns an error when provider match status is not started and check result task retrieval fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchNotStarted).Return(&savedProviderMatchNotStarted, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
				m.On("GetMatch", ctx, providerMatch.ProviderMatchID, providerTeamID, startsAt).Return(&providerAPIMatchNotStarted, nil).Once()
				return m
			},
			checkResultTaskRepository: func(t *testing.T) *mocks.CheckResultTaskRepository {
				t.Helper()
				m := mocks.NewCheckResultTaskRepository(t)
				m.On("FindByProviderMatchID", ctx, providerMatchID).Return(nil, unexpectedErr).Once()
				return m
			},
			expectedErr: fmt.Errorf("failed to get check result task: %w", unexpectedErr),
		},
		{
			name:  "it returns an error when provider match status is finished and reconciling the match fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&savedProviderMatchFinished, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchFinished}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Resolved, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(false, unexpectedErr).Once()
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
			expectedErr: fmt.Errorf("failed to reconcile match %d: %w", matchID, unexpectedErr),
		},
		{
			name:  "it returns an error when provider match status is finished and listing provider matches for reconciliation fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&savedProviderMatchFinished, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return(nil, unexpectedErr).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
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
			expectedErr: fmt.Errorf("failed to reconcile match %d: %w", matchID, unexpectedErr),
		},
		{
			name:  "it returns an error when provider match status is finished and getting the match for the disagreement check fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&savedProviderMatchFinished, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchFinished}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Resolved, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(false, nil).Once()
				m.On("One", ctx, models.Match{ID: matchID}).Return(nil, unexpectedErr).Once()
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
			expectedErr: fmt.Errorf("failed to reconcile match %d: %w", matchID, fmt.Errorf("failed to get match by id: %w", unexpectedErr)),
		},
		{
			name:  "it returns an error when provider match status is finished and subscriptions retrieval fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&savedProviderMatchFinished, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchFinished}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Resolved, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(true, nil).Once()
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
			name:  "it returns an error when provider match status is finished and creation of subscriber notifier task fails",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&savedProviderMatchFinished, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchFinished}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Resolved, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(true, nil).Once()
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
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&savedProviderMatchFinished, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchFinished}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Resolved, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(true, nil).Once()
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
			name:  "success - it notifies subscribers and marks the match resolved when provider match is finished",
			input: providerMatchID,
			providerMatchRepository: func(t *testing.T) *mocks.ProviderMatchRepository {
				t.Helper()
				m := mocks.NewProviderMatchRepository(t)
				m.On("FindByID", ctx, providerMatchID).Return(&providerMatch, nil).Once()
				m.On("Save", ctx, expectedProviderMatchFinished).Return(&savedProviderMatchFinished, nil).Once()
				m.On("ListByMatchID", ctx, matchID).Return([]models.ProviderMatch{expectedProviderMatchFinished}, nil).Once()
				return m
			},
			matchRepository: func(t *testing.T) *mocks.MatchRepository {
				t.Helper()
				m := mocks.NewMatchRepository(t)
				m.On("One", ctx, models.Match{ID: matchID}).Return(&pendingMatch, nil).Once()
				m.On("FinalizeIfPending", ctx, matchID, models.Match{ResultStatus: models.Resolved, HomeScore: &providerAPIMatchFinished.HomeScore, AwayScore: &providerAPIMatchFinished.AwayScore}).Return(true, nil).Once()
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
