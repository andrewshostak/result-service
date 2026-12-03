package testutils

import (
	"time"

	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmob"
	"github.com/brianvoe/gofakeit/v6"
)

func FakeMatchesResponse(options ...Option[fotmob.MatchesResponse]) fotmob.MatchesResponse {
	response := fotmob.MatchesResponse{
		Leagues: []fotmob.League{FakeClientLeague()},
	}

	applyOptions(&response, options...)

	return response
}

func FakeClientLeague(options ...Option[fotmob.League]) fotmob.League {
	league := fotmob.League{
		Ccode:            "ENG",
		Name:             "League",
		ParentLeagueName: "League Group 1",
		Matches:          []fotmob.Match{FakeClientMatch()},
	}

	applyOptions(&league, options...)

	return league
}

func FakeClientMatch(options ...Option[fotmob.Match]) fotmob.Match {
	match := fotmob.Match{
		ID:       uint(gofakeit.Uint32()),
		Home:     FakeClientTeam(),
		Away:     FakeClientTeam(),
		StatusID: 1,
		Status: fotmob.Status{
			UTCTime: gofakeit.Date().Format(time.RFC3339),
		},
	}

	applyOptions(&match, options...)

	return match
}

// FakeAppScript mirrors the exact structure of fotmob's real obfuscated app bundle, verified against two real captured bundles, parameterized with test ingredient values.
func FakeAppScript(buildTime, foo, suffix string) string {
	return "some unrelated minified js noise " +
		"r.headers[\"x-mas\"]=((e,t=new Date(Date.now()+f))=>{let r,n={url:e,code:t.getTime(),foo:\"" + foo + "\",buildTime:\"" + buildTime + "\"},o=u(`${JSON.stringify(n)}" + suffix + "`);return r=JSON.stringify({body:n,signature:o}),btoa(...)})(t)" +
		" more unrelated minified js noise"
}

func FakeClientTeam(options ...Option[fotmob.Team]) fotmob.Team {
	team := fotmob.Team{
		ID:       int(gofakeit.Int32()),
		Score:    gofakeit.IntRange(0, 9),
		Name:     gofakeit.Name(),
		LongName: gofakeit.Name(),
	}

	applyOptions(&team, options...)

	return team
}
