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

	if !s.canCheckResult(match) {
		s.logger.Error().Uint("match_id", match.ID).Uint("provider_match_id", providerMatchID).Msg(fmt.Sprintf("result check skipped: unexpected result status %s", match.ResultStatus))
		return nil
	}

	providerAPIMatch, err := s.getProviderMatch(ctx, *providerMatch, match.HomeTeamID)
	if err != nil {
		if errors.Is(err, ErrMatchNotFound) {
			s.logger.Info().Uint("match_id", match.ID).Str("provider", providerMatch.Provider).Msgf("provider match with id %s is not found", providerMatch.ProviderMatchID)
			return s.handleNotFoundProviderMatch(ctx, *match, *providerMatch)
		}

		if _, errUpdate := s.matchRepository.Update(ctx, match.ID, models.Match{ResultStatus: models.APIError}); errUpdate != nil {
			s.logger.Error().Uint("match_id", match.ID).Err(errUpdate).Msg("failed to update match status to api_error")
		}

		return fmt.Errorf("failed to get match from provider api for match %d (provider match %d): %w", match.ID, providerMatchID, err)
	}

	if _, err := s.providerMatchRepository.Save(ctx, providerAPIMatch.ToProviderMatch(match.ID, providerMatch.Provider)); err != nil {
		return fmt.Errorf("failed to save provider match with id %d and match id %d: %w", providerAPIMatch.ID, match.ID, err)
	}

	// TODO: temporary, remove once we have enough data on observed provider_status/provider_status_details values.
	event := s.logger.Info().Uint("match_id", match.ID).Uint("provider_match_id", providerMatchID).Str("status", string(providerAPIMatch.Status))
	if providerAPIMatch.ProviderStatus != nil {
		event = event.Str("provider_status", *providerAPIMatch.ProviderStatus)
	}
	if providerAPIMatch.ProviderStatusDetails != nil {
		event = event.Str("provider_status_details", *providerAPIMatch.ProviderStatusDetails)
	}
	event.Msg("received provider match status")

	switch providerAPIMatch.Status {
	// TODO: add a case for handling not-started matches
	case models.StatusMatchInProgress:
		return s.handleInPlayProviderMatch(ctx, *match, *providerMatch, providerAPIMatch.Time)
	case models.StatusMatchFinished:
		return s.handleFinishedMatch(ctx, match.ID, providerAPIMatch.HomeScore, providerAPIMatch.AwayScore)
	// if we receive here any other status - that is not expected, we should cancel the result check.
	// TODO: fotmob can report not_started/provider_status 25 ("Delayed") mid-match - this cancels the match instead of retrying.
	default:
		return s.handleMatchWithUnexpectedStatus(ctx, match.ID, providerAPIMatch.Status)
	}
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

// TODO: update provider match as well
func (s *ResultCheckerService) handleMatchWithUnexpectedStatus(ctx context.Context, matchID uint, providerMatchStatus models.ProviderMatchStatus) error {
	s.logger.Error().Uint("match_id", matchID).Msgf("result check cancelled: provider match status is %s", providerMatchStatus)

	if _, err := s.matchRepository.Update(ctx, matchID, models.Match{ResultStatus: models.Cancelled}); err != nil {
		return fmt.Errorf("failed to update result status of match: %w", err)
	}

	return nil
}

func (s *ResultCheckerService) handleFinishedMatch(ctx context.Context, matchID uint, homeScore, awayScore int) error {
	s.logger.Debug().Uint("match_id", matchID).Msg("match is finished, scheduling subscribers notifications")

	subscriptions, err := s.subscriptionRepository.ListByMatchAndStatus(ctx, matchID, models.PendingSub)
	if err != nil {
		return fmt.Errorf("failed to get subscriptions: %w", err)
	}

	if len(subscriptions) == 0 {
		s.logger.Error().Uint("match_id", matchID).Msg("no pending subscriptions found for the match")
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

	if _, err := s.matchRepository.Update(ctx, matchID, models.Match{ResultStatus: models.Received, HomeScore: &homeScore, AwayScore: &awayScore}); err != nil {
		return fmt.Errorf("failed to handle finished match: %w", err)
	}

	return nil
}

// handleNotFoundMatch marks a single provider's match as unknown.
// When a match is postponed to another date - it is removed from original date matches. In that case retrying doesn't make sense for that provider.
func (s *ResultCheckerService) handleNotFoundMatch(ctx context.Context, providerMatch models.ProviderMatch) error {
	providerMatch.Status = models.StatusMatchUnknown
	if _, err := s.providerMatchRepository.Save(ctx, providerMatch); err != nil {
		return fmt.Errorf("failed to update provider match: %w", err)
	}

	return nil
}

func (s *ResultCheckerService) canCheckResult(match *models.Match) bool {
	return match != nil && (match.ResultStatus == models.Scheduled || match.ResultStatus == models.APIError || match.ResultStatus == models.SchedulingError)
}

func (s *ResultCheckerService) handleInPlayProviderMatch(ctx context.Context, match models.Match, providerMatch models.ProviderMatch, providerStartsAt time.Time) error {
	s.logger.Debug().Uint("match_id", match.ID).Uint("provider_match_id", providerMatch.ID).Msg("match is in play, re-scheduling result check task")

	checkResultTask, err := s.checkResultTaskRepository.FindByProviderMatchID(ctx, providerMatch.ID)
	if err != nil {
		if errors.As(err, &models.ResourceNotFoundError{}) {
			return errors.New("match relation result check task doesn't exist")
		}

		return fmt.Errorf("failed to get check result task: %w", err)
	}

	scheduleAt := providerStartsAt.Add(s.config.FirstAttemptDelay)
	for i := uint(0); i < checkResultTask.AttemptNumber; i++ {
		scheduleAt = scheduleAt.Add(s.config.Interval)
	}

	attemptNumber := checkResultTask.AttemptNumber + 1

	if attemptNumber > s.config.MaxRetries {
		s.logger.Error().Uint("match_id", match.ID).Msgf("maximum number of attempts %d reached", s.config.MaxRetries)

		if _, errUpdate := s.matchRepository.Update(ctx, match.ID, models.Match{ResultStatus: models.Cancelled}); errUpdate != nil {
			return fmt.Errorf("failed to update match %d status to cancelled: %w", match.ID, errUpdate)
		}

		return nil
	}

	providerMatchID := providerMatch.ID
	task, err := s.taskClient.EnsureProviderResultCheckScheduled(ctx, providerMatchID, attemptNumber, scheduleAt)
	if err != nil {
		if _, errUpdate := s.matchRepository.Update(ctx, match.ID, models.Match{ResultStatus: models.SchedulingError}); errUpdate != nil {
			s.logger.Error().Uint("match_id", match.ID).Err(errUpdate).Msg("failed to update match status to scheduling_error")
		}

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

func (s *ResultCheckerService) handleNotFoundProviderMatch(ctx context.Context, match models.Match, providerMatch models.ProviderMatch) error {
	if err := s.handleNotFoundMatch(ctx, providerMatch); err != nil {
		return err
	}

	s.logger.Error().Uint("match_id", match.ID).Msg("result check cancelled: provider match not found")

	if _, err := s.matchRepository.Update(ctx, match.ID, models.Match{ResultStatus: models.Cancelled}); err != nil {
		return fmt.Errorf("failed to update match: %w", err)
	}

	return nil
}
