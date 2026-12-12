package config

import (
	"time"

	"github.com/caarlos0/env/v9"
)

type Server struct {
	App         App
	Fotmob      Fotmob
	Result      ResultCheck
	PG          PG
	GoogleCloud GoogleCloud
}

type BackfillAliases struct {
	PG     PG
	Fotmob Fotmob
}

type Migrate struct {
	PG PG
}

type EncryptSubscriptionKeys struct {
	PG  PG
	App App
}

type App struct {
	Port            string        `env:"PORT" envDefault:"8080"`
	HashedAPIKeys   []string      `env:"HASHED_API_KEYS" envSeparator:","`
	SecretKey       string        `env:"SECRET_KEY,required"`
	EncryptionKey   string        `env:"SUBSCRIPTION_ENCRYPTION_KEY,required"`
	Timeout         time.Duration `env:"TIMEOUT" envDefault:"10s"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"8s"` // 20% safety margin under Cloud Run's fixed ~10s SIGTERM-to-SIGKILL window
}

type Fotmob struct {
	APIBaseURL string `env:"FOTMOB_API_BASE_URL" envDefault:"https://www.fotmob.com"`
}

type ResultCheck struct {
	MaxRetries        uint          `env:"MAX_RETRIES" envDefault:"75"`
	Interval          time.Duration `env:"INTERVAL" envDefault:"5m"`
	FirstAttemptDelay time.Duration `env:"FIRST_ATTEMPT_DELAY" envDefault:"115m"`
}

type PG struct {
	Host         string `env:"PG_HOST" envDefault:"localhost"`
	User         string `env:"PG_USER" envDefault:"postgres"`
	Password     string `env:"PG_PASSWORD,required"`
	Port         string `env:"PG_PORT" envDefault:"5432"`
	Database     string `env:"PG_DATABASE" envDefault:"postgres"`
	MaxOpenConns int    `env:"PG_MAX_OPEN_CONNS" envDefault:"10"` // caps how many connections we take from the shared Supabase pooler pool
}

type GoogleCloud struct {
	ProjectID           string `env:"GOOGLE_CLOUD_PROJECT_ID,required"`
	Region              string `env:"GOOGLE_CLOUD_REGION,required"`
	TargetURL           string `env:"GOOGLE_CLOUD_TARGET_URL,required"` // target URL to be passed as 'audience' param when creating a cloud task. Then cloud tasks will call this URL.
	ServiceAccountEmail string `env:"GOOGLE_CLOUD_SERVICE_ACCOUNT_EMAIL,required"`

	CheckResultQueueName      string `env:"GOOGLE_CLOUD_CHECK_RESULT_QUEUE_NAME,required" envDefault:"check-result"`
	NotifySubscriberQueueName string `env:"GOOGLE_CLOUD_NOTIFY_SUBSCRIBER_QUEUE_NAME,required" envDefault:"notify-subscriber"`

	TasksURL string `env:"GOOGLE_CLOUD_TASKS_URL"` // needed for functional tests only. leave empty for real environments

	DispatchDeadline time.Duration `env:"GOOGLE_CLOUD_DISPATCH_DEADLINE" envDefault:"15s"` // Cloud Tasks requires this to be at least 15s
}

func Parse[T any]() T {
	config := new(T)
	if err := env.Parse(config); err != nil {
		panic(err)
	}

	return *config
}
