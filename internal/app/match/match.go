package match

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/app/models"
)

type MatchService struct {
	config                    config.ResultCheck
	aliasRepository           AliasRepository
	matchRepository           MatchRepository
	providerTeamRepository    ProviderTeamRepository
	providerMatchRepository   ProviderMatchRepository
	checkResultTaskRepository CheckResultTaskRepository
	matchProviders            []MatchProvider
	taskClient                TaskClient
	logger                    Logger
}

func NewMatchService(
	config config.ResultCheck,
	aliasRepository AliasRepository,
	matchRepository MatchRepository,
	providerTeamRepository ProviderTeamRepository,
	providerMatchRepository ProviderMatchRepository,
	checkResultTaskRepository CheckResultTaskRepository,
	matchProviders []MatchProvider,
	taskClient TaskClient,
	logger Logger,
) *MatchService {
	return &MatchService{
		config:                    config,
		aliasRepository:           aliasRepository,
		matchRepository:           matchRepository,
		providerTeamRepository:    providerTeamRepository,
		providerMatchRepository:   providerMatchRepository,
		checkResultTaskRepository: checkResultTaskRepository,
		matchProviders:            matchProviders,
		taskClient:                taskClient,
		logger:                    logger,
	}
}

func (s *MatchService) Create(ctx context.Context, request models.CreateMatchRequest) (uint, error) {
	aliasHome, err := s.findAlias(ctx, request.AliasHome)
	if err != nil {
		return 0, fmt.Errorf("failed to find home team alias: %w", err)
	}

	aliasAway, err := s.findAlias(ctx, request.AliasAway)
	if err != nil {
		return 0, fmt.Errorf("failed to find away team alias: %w", err)
	}

	match, errMatch := s.matchRepository.One(ctx, models.Match{
		StartsAt:   request.StartsAt,
		HomeTeamID: aliasHome.TeamID,
		AwayTeamID: aliasAway.TeamID,
	})
	if errMatch != nil && !errors.As(errMatch, &models.ResourceNotFoundError{}) {
		return 0, fmt.Errorf("failed to find match: %w", errMatch)
	}

	if match != nil {
		if s.isResultCheckScheduled(*match) {
			return match.ID, nil
		}

		if !s.isResultCheckExhausted(*match) {
			return 0, models.NewUnprocessableContentError(errors.New(fmt.Sprintf("match already exists with result status: %s", match.ResultStatus)))
		}
	}

	var matchID *uint
	if match != nil {
		matchID = &match.ID
	}

	// exhausted until proven otherwise: if scheduling fails below, nothing will ever retry it.
	match, err = s.matchRepository.Save(ctx, matchID, models.Match{
		HomeTeamID:   aliasHome.TeamID,
		AwayTeamID:   aliasAway.TeamID,
		StartsAt:     request.StartsAt,
		ResultStatus: models.Exhausted,
	})
	if err != nil {
		return 0, fmt.Errorf("failed to save match with team ids %d and %d starting at %s: %w", aliasHome.TeamID, aliasAway.TeamID, request.StartsAt, err)
	}

	scheduled, providerErrors := s.scheduleProviderMatches(ctx, *match, aliasHome.TeamID, aliasAway.TeamID, request.StartsAt)
	if !scheduled {
		return 0, models.NewUnprocessableContentError(errors.Join(providerErrors...))
	}

	_, err = s.matchRepository.Update(ctx, match.ID, models.Match{ResultStatus: models.Pending})
	if err != nil {
		return 0, fmt.Errorf("failed to update match status to %s: %w", models.Pending, err)
	}

	return match.ID, nil
}

func (s *MatchService) findAlias(ctx context.Context, alias string) (*models.Alias, error) {
	foundAlias, err := s.aliasRepository.Find(ctx, alias)
	if err != nil {
		return nil, fmt.Errorf("failed to find team alias: %w", err)
	}

	return foundAlias, nil
}

// scheduleProviderMatches lets each provider find and schedule its own match; one provider failing doesn't stop the others.
func (s *MatchService) scheduleProviderMatches(ctx context.Context, match models.Match, homeTeamID, awayTeamID uint, startsAt time.Time) (bool, []error) {
	var scheduled bool
	var providerErrors []error

	for _, finder := range s.matchProviders {
		name := finder.Name()

		providerAPIMatch, err := s.findProviderMatch(ctx, finder, name, homeTeamID, awayTeamID, startsAt)
		if err != nil {
			s.logger.Error().Err(err).Str("provider", name).Msg("provider match not scheduled")
			providerErrors = append(providerErrors, fmt.Errorf("%s: %w", name, err))
			continue
		}

		if !s.isResultCheckSchedulingAllowed(*providerAPIMatch) {
			err := fmt.Errorf("%s: result check scheduling is not allowed, provider match status is %s", name, providerAPIMatch.Status)
			s.logger.Error().Err(err).Msg("provider match not scheduled")
			providerErrors = append(providerErrors, err)
			continue
		}

		if err := s.saveProviderMatchAndScheduleCheck(ctx, match, *providerAPIMatch, name, startsAt); err != nil {
			s.logger.Error().Err(err).Str("provider", name).Msg("provider match not scheduled")
			providerErrors = append(providerErrors, fmt.Errorf("%s: %w", name, err))
			continue
		}

		scheduled = true
	}

	return scheduled, providerErrors
}

func (s *MatchService) findProviderMatch(ctx context.Context, finder MatchProvider, providerName string, homeTeamID, awayTeamID uint, startsAt time.Time) (*models.ProviderAPIMatch, error) {
	providerTeamHome, err := s.providerTeamRepository.FindByTeamAndProvider(ctx, homeTeamID, providerName)
	if err != nil {
		return nil, fmt.Errorf("provider team for home team id %d not found: %w", homeTeamID, err)
	}

	providerTeamAway, err := s.providerTeamRepository.FindByTeamAndProvider(ctx, awayTeamID, providerName)
	if err != nil {
		return nil, fmt.Errorf("provider team for away team id %d not found: %w", awayTeamID, err)
	}

	providerAPIMatch, err := finder.FindMatch(ctx, providerTeamHome.ProviderTeamID, providerTeamAway.ProviderTeamID, startsAt)
	if err != nil {
		return nil, fmt.Errorf("failed to find match: %w", err)
	}

	return providerAPIMatch, nil
}

func (s *MatchService) saveProviderMatchAndScheduleCheck(ctx context.Context, match models.Match, providerAPIMatch models.ProviderAPIMatch, providerName string, requestStartsAt time.Time) error {
	savedProviderMatch, err := s.providerMatchRepository.Save(ctx, providerAPIMatch.ToProviderMatch(match.ID, providerName))
	if err != nil {
		return fmt.Errorf("failed to save provider match with id %d and match id %d: %w", providerAPIMatch.ID, match.ID, err)
	}

	firstCheckBaseTime := earliestOf(requestStartsAt, providerAPIMatch.Time)
	task, err := s.taskClient.EnsureProviderResultCheckScheduled(ctx, savedProviderMatch.ID, 1, firstCheckBaseTime.Add(s.config.FirstAttemptDelay))
	if err != nil {
		return fmt.Errorf("failed to schedule result check task: %w", err)
	}

	if _, err := s.checkResultTaskRepository.Save(ctx, models.CheckResultTask{
		ProviderMatchID: &savedProviderMatch.ID,
		Name:            task.Name,
		AttemptNumber:   1,
		ExecuteAt:       task.ExecuteAt,
	}); err != nil {
		return fmt.Errorf("failed to save result-check task: %w", err)
	}

	s.logger.Debug().Uint("match_id", match.ID).Str("provider", providerName).Time("execute_at", task.ExecuteAt).Msg("provider match saved & check result task scheduled")

	return nil
}

func (s *MatchService) isResultCheckSchedulingAllowed(providerAPIMatch models.ProviderAPIMatch) bool {
	return providerAPIMatch.Status == models.StatusMatchNotStarted || providerAPIMatch.Status == models.StatusMatchInProgress
}

func (s *MatchService) isResultCheckScheduled(match models.Match) bool {
	return match.ResultStatus == models.Pending
}

func (s *MatchService) isResultCheckExhausted(match models.Match) bool {
	return match.ResultStatus == models.Exhausted
}

// earliestOf picks the earlier kickoff time to schedule the first check off: too early is
// harmless (it just retries), too late is not self-correcting.
func earliestOf(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
