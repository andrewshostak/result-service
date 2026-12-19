package fotmobscraping_test

import (
	"testing"

	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmobscraping"
	"github.com/andrewshostak/result-service/internal/app/models"
	"github.com/stretchr/testify/assert"
)

func TestToDomainProviderMatchStatus(t *testing.T) {
	tests := []struct {
		name   string
		status fotmobscraping.Status
		result models.ProviderMatchStatus
	}{
		{
			name:   "cancelled takes priority over everything else",
			status: fotmobscraping.Status{Cancelled: true, Finished: true, Awarded: true, Started: true, Ongoing: true},
			result: models.StatusMatchCancelled,
		},
		{
			name:   "finished",
			status: fotmobscraping.Status{Finished: true, Reason: &fotmobscraping.Reason{Short: "FT"}},
			result: models.StatusMatchFinished,
		},
		{
			name:   "awarded is treated as finished",
			status: fotmobscraping.Status{Awarded: true},
			result: models.StatusMatchFinished,
		},
		{
			name:   "started and ongoing",
			status: fotmobscraping.Status{Started: true, Ongoing: true},
			result: models.StatusMatchInProgress,
		},
		{
			name:   "started only",
			status: fotmobscraping.Status{Started: true},
			result: models.StatusMatchInProgress,
		},
		{
			name:   "ongoing only",
			status: fotmobscraping.Status{Ongoing: true},
			result: models.StatusMatchInProgress,
		},
		{
			name:   "nothing set",
			status: fotmobscraping.Status{},
			result: models.StatusMatchNotStarted,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.result, fotmobscraping.ToDomainProviderMatchStatus(tt.status))
		})
	}
}
