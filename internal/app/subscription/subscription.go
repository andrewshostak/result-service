package subscription

import (
	"context"
	"errors"
	"fmt"

	"github.com/andrewshostak/result-service/internal/app/models"
)

type SubscriptionService struct {
	subscriptionRepository    SubscriptionRepository
	matchRepository           MatchRepository
	aliasRepository           AliasRepository
	checkResultTaskRepository CheckResultTaskRepository
	taskClient                TaskClient
	logger                    Logger
}

func NewSubscriptionService(
	subscriptionRepository SubscriptionRepository,
	matchRepository MatchRepository,
	aliasRepository AliasRepository,
	checkResultTaskRepository CheckResultTaskRepository,
	taskClient TaskClient,
	logger Logger,
) *SubscriptionService {
	return &SubscriptionService{
		subscriptionRepository:    subscriptionRepository,
		matchRepository:           matchRepository,
		aliasRepository:           aliasRepository,
		checkResultTaskRepository: checkResultTaskRepository,
		taskClient:                taskClient,
		logger:                    logger,
	}
}

func (s *SubscriptionService) Create(ctx context.Context, request models.CreateSubscriptionRequest) error {
	match, err := s.matchRepository.One(ctx, models.Match{ID: request.MatchID})
	if err != nil {
		return fmt.Errorf("failed to get a match: %w", err)
	}

	if !s.isMatchResultScheduled(*match) {
		return models.NewUnprocessableContentError(errors.New("match result status doesn't allow to create a subscription"))
	}

	_, err = s.subscriptionRepository.Create(ctx, models.Subscription{
		MatchID: request.MatchID,
		Key:     request.SecretKey,
		Url:     request.URL,
	})

	if errors.As(err, &models.ResourceAlreadyExistsError{}) {
		s.logger.Error().Uint("subscription_id", match.ID).Msg("subscription already exists")
		return nil
	}

	if err != nil {
		return fmt.Errorf("failed to create subscription: %w", err)
	}

	s.logger.Debug().Uint("subscription_id", match.ID).Msg("subscription created")

	return nil
}

func (s *SubscriptionService) Delete(ctx context.Context, request models.DeleteSubscriptionRequest) error {
	aliasHome, err := s.aliasRepository.Find(ctx, request.AliasHome)
	if err != nil {
		return fmt.Errorf("failed to find home team alias: %w", err)
	}

	aliasAway, err := s.aliasRepository.Find(ctx, request.AliasAway)
	if err != nil {
		return fmt.Errorf("failed to find away team alias: %w", err)
	}

	match, err := s.matchRepository.One(ctx, models.Match{
		StartsAt:   request.StartsAt,
		HomeTeamID: aliasHome.TeamID,
		AwayTeamID: aliasAway.TeamID,
	})
	if err != nil {
		s.logger.Error().
			Err(err).
			Uint("home_team_id", aliasHome.TeamID).
			Uint("away_team_id", aliasAway.TeamID).
			Time("starts_at", request.StartsAt).
			Msg("failed to find match")
		return nil
	}

	subscription, err := s.subscriptionRepository.One(ctx, match.ID, request.SecretKey, request.BaseURL)
	if err != nil {
		s.logger.Error().
			Err(err).
			Uint("match_id", match.ID).
			Str("base_url", request.BaseURL).
			Msg("failed to find subscription")
		return nil
	}

	if s.isSubscriberNotified(*subscription) {
		return models.NewUnprocessableContentError(errors.New("not allowed to delete successfully notified subscription"))
	}

	// TODO: race condition on concurrent deletes for the same match, see docs/subscription-delete-race-condition.md
	subscriptions, err := s.subscriptionRepository.List(ctx, match.ID)
	if err != nil {
		return fmt.Errorf("failed to check other subscriptions presence: %w", err)
	}

	if hasOtherSubscriptions(subscriptions, subscription.ID) {
		if err := s.subscriptionRepository.Delete(ctx, subscription.ID); err != nil {
			return fmt.Errorf("failed to delete subscription: %w", err)
		}

		s.logger.Debug().Uint("subscription_id", subscription.ID).Msg("subscription deleted")

		return nil
	}

	// must resolve these before matchRepository.Delete, which cascades them away
	checkResultTasks, err := s.checkResultTaskRepository.ListByMatchID(ctx, match.ID)
	if err != nil {
		return fmt.Errorf("failed to list check result tasks: %w", err)
	}

	if len(checkResultTasks) == 0 {
		return fmt.Errorf("match relation check result task does not exist: match id %d", match.ID)
	}

	for _, task := range checkResultTasks {
		if err := s.taskClient.DeleteResultCheckTask(ctx, task.Name); err != nil {
			return fmt.Errorf("failed to delete result-check task %s: %w", task.Name, err)
		}
	}

	// triggers a cascading delete of this match's subscriptions, provider_matches, and check_result_tasks
	if err := s.matchRepository.Delete(ctx, match.ID); err != nil {
		return fmt.Errorf("failed to delete match: %w", err)
	}

	s.logger.Debug().Uint("match_id", match.ID).Msg("match & result check task(s) deleted")

	return nil
}

func (s *SubscriptionService) isMatchResultScheduled(match models.Match) bool {
	return match.ResultStatus == models.Scheduled
}

func (s *SubscriptionService) isSubscriberNotified(subscription models.Subscription) bool {
	return subscription.Status == models.SuccessfulSub
}

func hasOtherSubscriptions(subscriptions []models.Subscription, excludeID uint) bool {
	for _, subscription := range subscriptions {
		if subscription.ID != excludeID {
			return true
		}
	}

	return false
}
