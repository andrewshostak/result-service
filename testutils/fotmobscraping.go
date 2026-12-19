package testutils

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmobscraping"
	"github.com/brianvoe/gofakeit/v6"
)

func FakeFixture(options ...Option[fotmobscraping.Fixture]) fotmobscraping.Fixture {
	fixture := fotmobscraping.Fixture{
		ID:   uint(gofakeit.Uint32()),
		Home: FakeFixtureTeam(),
		Away: FakeFixtureTeam(),
		Status: fotmobscraping.Status{
			UTCTime: gofakeit.Date().Format(time.RFC3339),
		},
	}

	applyOptions(&fixture, options...)

	return fixture
}

func FakeFixtureTeam(options ...Option[fotmobscraping.Team]) fotmobscraping.Team {
	team := fotmobscraping.Team{
		ID:    int(gofakeit.Int32()),
		Name:  gofakeit.Name(),
		Score: gofakeit.IntRange(0, 9),
	}

	applyOptions(&team, options...)

	return team
}

func FakeTeamFixturesHTML(teamID string, fixtures []fotmobscraping.Fixture) string {
	var data fotmobscraping.TeamData
	data.Fixtures.AllFixtures.Fixtures = fixtures

	dataJSON, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}

	pageProps := fotmobscraping.TeamPageProps{
		Fallback: map[string]json.RawMessage{
			fmt.Sprintf("team-%s", teamID): dataJSON,
		},
	}

	pagePropsJSON, err := json.Marshal(pageProps)
	if err != nil {
		panic(err)
	}

	return fmt.Sprintf(`<html><body><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":%s}}</script></body></html>`, pagePropsJSON)
}
