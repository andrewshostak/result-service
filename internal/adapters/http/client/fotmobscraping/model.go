package fotmobscraping

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/andrewshostak/result-service/internal/app/models"
)

type nextData struct {
	Props struct {
		PageProps json.RawMessage `json:"pageProps"`
	} `json:"props"`
}

type TeamPageProps struct {
	Fallback map[string]json.RawMessage `json:"fallback"`
}

type TeamData struct {
	Fixtures struct {
		AllFixtures struct {
			Fixtures []Fixture `json:"fixtures"`
		} `json:"allFixtures"`
	} `json:"fixtures"`
}

type Fixture struct {
	ID     uint   `json:"id"`
	Home   Team   `json:"home"`
	Away   Team   `json:"away"`
	Status Status `json:"status"`
}

type Team struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Score int    `json:"score"`
}

type Status struct {
	UTCTime   string  `json:"utcTime"`
	Started   bool    `json:"started"`
	Finished  bool    `json:"finished"`
	Ongoing   bool    `json:"ongoing"`
	Cancelled bool    `json:"cancelled"`
	Awarded   bool    `json:"awarded"`
	Reason    *Reason `json:"reason"`
}

func (s Status) Details() string {
	details := fmt.Sprintf("started=%t finished=%t ongoing=%t cancelled=%t awarded=%t", s.Started, s.Finished, s.Ongoing, s.Cancelled, s.Awarded)
	if s.Reason != nil {
		details += fmt.Sprintf(" reason_short=%s reason_short_key=%s reason_long=%s reason_long_key=%s", s.Reason.Short, s.Reason.ShortKey, s.Reason.Long, s.Reason.LongKey)
	}

	return details
}

type Reason struct {
	Short    string `json:"short"`
	ShortKey string `json:"shortKey"`
	Long     string `json:"long"`
	LongKey  string `json:"longKey"`
}

func toDomainProviderAPIMatches(fixtures []Fixture) ([]models.ProviderAPIMatch, error) {
	matches := make([]models.ProviderAPIMatch, 0, len(fixtures))
	for _, f := range fixtures {
		startsAt, err := time.Parse(time.RFC3339, f.Status.UTCTime)
		if err != nil {
			return nil, fmt.Errorf("unable to parse match starting time %s: %w", f.Status.UTCTime, err)
		}

		var providerStatus *string
		if f.Status.Reason != nil {
			reasonShort := f.Status.Reason.Short
			providerStatus = &reasonShort
		}

		statusDetails := f.Status.Details()

		matches = append(matches, models.ProviderAPIMatch{
			ID:                    f.ID,
			HomeID:                strconv.Itoa(f.Home.ID),
			AwayID:                strconv.Itoa(f.Away.ID),
			HomeScore:             f.Home.Score,
			AwayScore:             f.Away.Score,
			Time:                  startsAt,
			Status:                ToDomainProviderMatchStatus(f.Status),
			ProviderStatus:        providerStatus,
			ProviderStatusDetails: &statusDetails,
		})
	}

	return matches, nil
}

func ToDomainProviderMatchStatus(s Status) models.ProviderMatchStatus {
	switch {
	case s.Cancelled:
		return models.StatusMatchCancelled
	case s.Finished, s.Awarded:
		return models.StatusMatchFinished
	case s.Started, s.Ongoing:
		return models.StatusMatchInProgress
	default:
		return models.StatusMatchNotStarted
	}
}
