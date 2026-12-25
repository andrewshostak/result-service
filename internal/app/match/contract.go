package match

import (
	"context"
	"errors"
	"time"

	"github.com/andrewshostak/result-service/internal/app/models"
	"github.com/rs/zerolog"
)

var ErrMatchNotFound = errors.New("match not found")

type AliasRepository interface {
	Find(ctx context.Context, alias string) (*models.Alias, error)
}

type MatchRepository interface {
	One(ctx context.Context, search models.Match) (*models.Match, error)
	Save(ctx context.Context, id *uint, match models.Match) (*models.Match, error)
	Update(ctx context.Context, id uint, match models.Match) (*models.Match, error)
	FinalizeIfPending(ctx context.Context, id uint, match models.Match) (bool, error)
}

type ProviderTeamRepository interface {
	FindByTeamAndProvider(ctx context.Context, teamID uint, provider string) (*models.ProviderTeam, error)
}

type ProviderMatchRepository interface {
	Save(ctx context.Context, providerMatch models.ProviderMatch) (*models.ProviderMatch, error)
	FindByID(ctx context.Context, id uint) (*models.ProviderMatch, error)
	ListByMatchID(ctx context.Context, matchID uint) ([]models.ProviderMatch, error)
}

type CheckResultTaskRepository interface {
	Save(ctx context.Context, checkResultTask models.CheckResultTask) (*models.CheckResultTask, error)
	FindByProviderMatchID(ctx context.Context, providerMatchID uint) (*models.CheckResultTask, error)
}

type SubscriptionRepository interface {
	ListByMatchAndStatus(ctx context.Context, matchID uint, status models.SubscriptionStatus) ([]models.Subscription, error)
	Update(ctx context.Context, id uint, subscription models.Subscription) error
}

type MatchProvider interface {
	FindMatch(ctx context.Context, homeProviderTeamID, awayProviderTeamID string, startsAt time.Time) (*models.ProviderAPIMatch, error)
	GetMatch(ctx context.Context, providerMatchID, homeProviderTeamID string, startsAt time.Time) (*models.ProviderAPIMatch, error)
	Name() string
}

type TaskClient interface {
	EnsureProviderResultCheckScheduled(ctx context.Context, providerMatchID uint, attempt uint, scheduleAt time.Time) (*models.Task, error)
	ScheduleSubscriberNotification(ctx context.Context, subscriptionID uint) error
}

type Logger interface {
	Error() *zerolog.Event
	Info() *zerolog.Event
	Debug() *zerolog.Event
}
