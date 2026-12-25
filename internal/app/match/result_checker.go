package match

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/app/models"
)

type ResultCheckerService struct {
	config                    config.ResultCheck
	matchRepository           MatchRepository
	providerTeamRepository    ProviderTeamRepository
	providerMatchRepository   ProviderMatchRepository
	subscriptionRepository    SubscriptionRepository
	checkResultTaskRepository CheckResultTaskRepository
	matchProviders            []MatchProvider
	taskClient                TaskClient
	logger                    Logger
}

func NewResultCheckerService(
	config config.ResultCheck,
	matchRepository MatchRepository,
	providerTeamRepository ProviderTeamRepository,
	providerMatchRepository ProviderMatchRepository,
	subscriptionRepository SubscriptionRepository,
	checkResultTaskRepository CheckResultTaskRepository,
	taskClient TaskClient,
	matchProviders []MatchProvider,
	logger Logger,
) *ResultCheckerService {
	return &ResultCheckerService{
		config:                    config,
		matchRepository:           matchRepository,
		providerTeamRepository:    providerTeamRepository,
		providerMatchRepository:   providerMatchRepository,
		subscriptionRepository:    subscriptionRepository,
		checkResultTaskRepository: checkResultTaskRepository,
		taskClient:                taskClient,
		matchProviders:            matchProviders,
		logger:                    logger,
	}
}

func (s *ResultCheckerService) CheckProviderMatchResult(ctx context.Context, providerMatchID uint) error {
	providerMatch, err := s.providerMatchRepository.FindByID(ctx, providerMatchID)
	if err != nil {
		return fmt.Errorf("failed to get provider match by id: %w", err)
	}

	match, err := s.matchRepository.One(ctx, models.Match{ID: providerMatch.MatchID})
	if err != nil {
		return fmt.Errorf("failed to get match by id: %w", err)
	}

	// Already has a final answer, likely a Cloud Tasks retry after reconcileAndNotify failed - skip the provider call and just retry reconcile/notify.
	if isProviderMatchTerminal(providerMatch.Status) {
		s.logger.Info().Uint("match_id", match.ID).Uint("provider_match_id", providerMatchID).Str("status", string(providerMatch.Status)).Msg("provider match already has a final answer, skipping provider call")
		return s.reconcileAndNotify(ctx, match.ID)
	}

	providerAPIMatch, err := s.getProviderMatch(ctx, *providerMatch, match.HomeTeamID)
	if err != nil {
		if errors.Is(err, ErrMatchNotFound) {
			s.logger.Info().Uint("match_id", match.ID).Str("provider", providerMatch.Provider).Msgf("provider match with id %s is not found", providerMatch.ProviderMatchID)
			return s.handleNotFoundProviderMatch(ctx, *match, *providerMatch)
		}

		return fmt.Errorf("failed to get match from provider api for match %d (provider match %d): %w", match.ID, providerMatchID, err)
	}

	providerMatch, err = s.providerMatchRepository.Save(ctx, providerAPIMatch.ToProviderMatch(match.ID, providerMatch.Provider))
	if err != nil {
		return fmt.Errorf("failed to save provider match with id %d and match id %d: %w", providerAPIMatch.ID, match.ID, err)
	}

	s.logProviderMatchStatus(*match, providerMatchID, providerMatch.Provider, *providerAPIMatch)

	switch providerAPIMatch.Status {
	case models.StatusMatchInProgress:
		if err := s.handleInPlayProviderMatch(ctx, *match, *providerMatch); err != nil {
			return err
		}
	case models.StatusMatchNotStarted:
		if err := s.handleNotStartedProviderMatch(ctx, *match, *providerMatch); err != nil {
			return err
		}
	case models.StatusMatchFinished, models.StatusMatchCancelled:
		// Nothing left for this provider's own chain - its outcome is already saved above.
	default:
		s.logger.Error().Uint("match_id", match.ID).Uint("provider_match_id", providerMatchID).Msgf("unexpected provider match status %s", providerAPIMatch.Status)
	}

	return s.reconcileAndNotify(ctx, match.ID)
}

func (s *ResultCheckerService) getProviderMatch(ctx context.Context, providerMatch models.ProviderMatch, homeTeamID uint) (*models.ProviderAPIMatch, error) {
	provider, err := s.findMatchProvider(providerMatch.Provider)
	if err != nil {
		return nil, err
	}

	providerTeam, err := s.providerTeamRepository.FindByTeamAndProvider(ctx, homeTeamID, providerMatch.Provider)
	if err != nil {
		return nil, fmt.Errorf("provider team for home team id %d not found: %w", homeTeamID, err)
	}

	return provider.GetMatch(ctx, providerMatch.ProviderMatchID, providerTeam.ProviderTeamID, providerMatch.StartsAt)
}

func (s *ResultCheckerService) findMatchProvider(providerName string) (MatchProvider, error) {
	for _, provider := range s.matchProviders {
		if provider.Name() == providerName {
			return provider, nil
		}
	}

	return nil, fmt.Errorf("no registered provider named %s", providerName)
}

func (s *ResultCheckerService) handleInPlayProviderMatch(ctx context.Context, match models.Match, providerMatch models.ProviderMatch) error {
	s.logger.Debug().Uint("match_id", match.ID).Uint("provider_match_id", providerMatch.ID).Msg("match is in play, re-scheduling result check task")

	checkResultTask, err := s.checkResultTaskRepository.FindByProviderMatchID(ctx, providerMatch.ID)
	if err != nil {
		if errors.As(err, &models.ResourceNotFoundError{}) {
			return errors.New("match relation result check task doesn't exist")
		}

		return fmt.Errorf("failed to get check result task: %w", err)
	}

	scheduleAt := checkResultTask.ExecuteAt.Add(s.config.Interval)

	return s.rescheduleOrGiveUp(ctx, match, providerMatch, *checkResultTask, scheduleAt)
}

// A postponed match may disappear from the provider's original-date listing - retrying won't help, so mark it unknown.
func (s *ResultCheckerService) handleNotFoundProviderMatch(ctx context.Context, match models.Match, providerMatch models.ProviderMatch) error {
	providerMatch.Status = models.StatusMatchUnknown
	if _, err := s.providerMatchRepository.Save(ctx, providerMatch); err != nil {
		return fmt.Errorf("failed to update provider match: %w", err)
	}

	s.logger.Info().Uint("match_id", match.ID).Uint("provider_match_id", providerMatch.ID).Msg("provider match not found, marked as unknown")

	return s.reconcileAndNotify(ctx, match.ID)
}

// A delayed kickoff, not a bug - re-checks after a full FirstAttemptDelay from now, not from the original kickoff time.
func (s *ResultCheckerService) handleNotStartedProviderMatch(ctx context.Context, match models.Match, providerMatch models.ProviderMatch) error {
	s.logger.Debug().Uint("match_id", match.ID).Uint("provider_match_id", providerMatch.ID).Msg("match not started yet, re-scheduling result check task")

	checkResultTask, err := s.checkResultTaskRepository.FindByProviderMatchID(ctx, providerMatch.ID)
	if err != nil {
		if errors.As(err, &models.ResourceNotFoundError{}) {
			return errors.New("match relation result check task doesn't exist")
		}

		return fmt.Errorf("failed to get check result task: %w", err)
	}

	scheduleAt := time.Now().Add(s.config.FirstAttemptDelay)

	return s.rescheduleOrGiveUp(ctx, match, providerMatch, *checkResultTask, scheduleAt)
}

// TODO: temporary, remove once we have enough data on observed provider_status/provider_status_details values.
func (s *ResultCheckerService) logProviderMatchStatus(match models.Match, providerMatchID uint, provider string, providerAPIMatch models.ProviderAPIMatch) {
	event := s.logger.Info().Uint("match_id", match.ID).Uint("provider_match_id", providerMatchID).Str("provider", provider).Str("status", string(providerAPIMatch.Status))
	if providerAPIMatch.ProviderStatus != nil {
		event = event.Str("provider_status", *providerAPIMatch.ProviderStatus)
	}
	if providerAPIMatch.ProviderStatusDetails != nil {
		event = event.Str("provider_status_details", *providerAPIMatch.ProviderStatusDetails)
	}
	event.Msg("received provider match status")
}

// Bundled so every caller gets both for free: notify only runs when this call is the one that resolved the match.
func (s *ResultCheckerService) reconcileAndNotify(ctx context.Context, matchID uint) error {
	resolved, err := s.reconcileMatch(ctx, matchID)
	if err != nil {
		return fmt.Errorf("failed to reconcile match %d: %w", matchID, err)
	}

	if resolved {
		return s.scheduleSubscriberNotifications(ctx, matchID)
	}

	return nil
}

// The only path that writes Match after creation. FinalizeIfPending's conditional write lets concurrent providers race safely - whoever lands first wins.
func (s *ResultCheckerService) reconcileMatch(ctx context.Context, matchID uint) (bool, error) {
	providerMatches, err := s.providerMatchRepository.ListByMatchID(ctx, matchID)
	if err != nil {
		return false, err
	}

	target, ok := decideMatchOutcome(providerMatches)
	if !ok {
		return false, nil
	}

	updated, err := s.matchRepository.FinalizeIfPending(ctx, matchID, target)
	if err != nil {
		return false, err
	}

	if !updated {
		current, err := s.matchRepository.One(ctx, models.Match{ID: matchID})
		if err != nil {
			return false, fmt.Errorf("failed to get match by id: %w", err)
		}

		if current.ResultStatus != target.ResultStatus {
			s.logger.Error().
				Uint("match_id", matchID).
				Str("attempted_result_status", string(target.ResultStatus)).
				Str("actual_result_status", string(current.ResultStatus)).
				Msg("providers disagree on match outcome")

			return false, nil
		}

		if target.ResultStatus == models.Resolved && scoresMismatch(*current, target) {
			s.logger.Error().
				Uint("match_id", matchID).
				Int("attempted_home_score", *target.HomeScore).
				Int("attempted_away_score", *target.AwayScore).
				Any("actual_home_score", current.HomeScore).
				Any("actual_away_score", current.AwayScore).
				Msg("providers disagree on match score")
		}

		// Already recorded by us or another provider - safe to report resolved since ScheduleSubscriberNotification is idempotent by task name.
		return target.ResultStatus == models.Resolved, nil
	}

	s.logger.Info().Uint("match_id", matchID).Str("result_status", string(target.ResultStatus)).Msg("match reconciled")

	return target.ResultStatus == models.Resolved, nil
}

// Schedules the next check, or marks this provider's match unknown once MaxRetries is exhausted; the caller reconciles either way.
func (s *ResultCheckerService) rescheduleOrGiveUp(ctx context.Context, match models.Match, providerMatch models.ProviderMatch, checkResultTask models.CheckResultTask, scheduleAt time.Time) error {
	attemptNumber := checkResultTask.AttemptNumber + 1

	if attemptNumber > s.config.MaxRetries {
		s.logger.Error().Uint("match_id", match.ID).Uint("provider_match_id", providerMatch.ID).Msgf("maximum number of attempts %d reached", s.config.MaxRetries)

		providerMatch.Status = models.StatusMatchUnknown
		if _, err := s.providerMatchRepository.Save(ctx, providerMatch); err != nil {
			return fmt.Errorf("failed to mark provider match %d as unknown: %w", providerMatch.ID, err)
		}

		return nil
	}

	providerMatchID := providerMatch.ID
	task, err := s.taskClient.EnsureProviderResultCheckScheduled(ctx, providerMatchID, attemptNumber, scheduleAt)
	if err != nil {
		return fmt.Errorf("failed to re-schedule result check task for match %d (provider match %d, attempt %d, scheduled at %s): %w", match.ID, providerMatchID, attemptNumber, scheduleAt, err)
	}

	if _, err := s.checkResultTaskRepository.Save(ctx, models.CheckResultTask{
		ProviderMatchID: &providerMatchID,
		Name:            task.Name,
		AttemptNumber:   attemptNumber,
		ExecuteAt:       task.ExecuteAt,
	}); err != nil {
		return fmt.Errorf("failed to update result check task: %w", err)
	}

	return nil
}

func (s *ResultCheckerService) scheduleSubscriberNotifications(ctx context.Context, matchID uint) error {
	subscriptions, err := s.subscriptionRepository.ListByMatchAndStatus(ctx, matchID, models.PendingSub)
	if err != nil {
		return fmt.Errorf("failed to get subscriptions: %w", err)
	}

	for _, subscription := range subscriptions {
		err := s.taskClient.ScheduleSubscriberNotification(ctx, subscription.ID)
		if err != nil && !errors.As(err, &models.ResourceAlreadyExistsError{}) {
			errUpdate := s.subscriptionRepository.Update(ctx, subscription.ID, models.Subscription{Status: models.SchedulingErrorSub, SubscriberError: nil})
			if errUpdate != nil {
				s.logger.Error().Err(errUpdate).Uint("subscription_id", subscription.ID).Msg(fmt.Sprintf("failed to update subscription status to: %s", string(models.SchedulingErrorSub)))
			}

			return fmt.Errorf("failed to schedule subscriber notification for subscription %d: %w", subscription.ID, err)
		}
	}

	return nil
}

// decideMatchOutcome checks the match's provider matches, in order, for the first rule that fires:
//   - at least one is Finished -> resolved, with that provider's score.
//   - else at least one is Cancelled -> cancelled.
//   - else every one of them is Unknown (all providers gave up) -> exhausted.
//   - else -> nothing decided yet, ok is false.
func decideMatchOutcome(providerMatches []models.ProviderMatch) (models.Match, bool) {
	for _, pm := range providerMatches {
		if pm.Status == models.StatusMatchFinished {
			homeScore, awayScore := pm.HomeScore, pm.AwayScore
			return models.Match{ResultStatus: models.Resolved, HomeScore: &homeScore, AwayScore: &awayScore}, true
		}
	}

	for _, pm := range providerMatches {
		if pm.Status == models.StatusMatchCancelled {
			return models.Match{ResultStatus: models.Cancelled}, true
		}
	}

	if len(providerMatches) == 0 {
		return models.Match{}, false
	}

	for _, pm := range providerMatches {
		if pm.Status != models.StatusMatchUnknown {
			return models.Match{}, false
		}
	}

	return models.Match{ResultStatus: models.Exhausted}, true
}

// True once a provider has nothing left to learn on its own: a final answer (finished/cancelled) or it gave up (unknown).
func isProviderMatchTerminal(status models.ProviderMatchStatus) bool {
	return status == models.StatusMatchFinished || status == models.StatusMatchCancelled || status == models.StatusMatchUnknown
}

func scoresMismatch(current, target models.Match) bool {
	return current.HomeScore == nil || current.AwayScore == nil || *current.HomeScore != *target.HomeScore || *current.AwayScore != *target.AwayScore
}
