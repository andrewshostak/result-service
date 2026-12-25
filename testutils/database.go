package testutils

import (
	"strconv"
	"testing"

	"github.com/andrewshostak/result-service/internal/adapters/repository"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func SetupTeamsWithRelations(t *testing.T, db *sqlx.DB) []TeamSeed {
	t.Helper()

	aliases := []string{"Arsenal", "Barcelona", "Juventus"}

	teamSeeds := make([]TeamSeed, 0, len(aliases))
	for i := range aliases {
		providerTeamID := i + 1
		teamID := SetupTeamWithRelations(t, db, aliases[i], providerTeamID)

		teamSeeds = append(teamSeeds, TeamSeed{
			TeamID:         teamID,
			ProviderTeamID: uint(providerTeamID),
			Alias:          aliases[i],
		})
	}

	return teamSeeds
}

func SetupTeamWithRelations(t *testing.T, db *sqlx.DB, alias string, providerTeamID int) uint {
	t.Helper()

	teamID := CreateTeam(t, db)
	CreateAlias(t, db, alias, teamID)
	CreateProviderTeam(t, db, teamID, strconv.Itoa(providerTeamID))
	return teamID
}

func CreateProviderTeam(t *testing.T, db *sqlx.DB, teamID uint, providerTeamID string) {
	t.Helper()

	_, err := db.Exec("INSERT INTO provider_teams (team_id, provider, provider_team_id) VALUES ($1, 'fotmob_scraping', $2)", teamID, providerTeamID)
	require.NoError(t, err)
}

func CreateAlias(t *testing.T, db *sqlx.DB, alias string, teamID uint) {
	t.Helper()

	aliasCreationQuery := "INSERT INTO aliases (team_id, alias) VALUES ($1, $2)"

	_, err := db.Exec(aliasCreationQuery, teamID, alias)
	require.NoError(t, err)
}

func CreateProviderMatch(t *testing.T, db *sqlx.DB, providerMatch repository.ProviderMatch) repository.ProviderMatch {
	t.Helper()

	var created repository.ProviderMatch
	query := "INSERT INTO provider_matches (match_id, provider, provider_match_id, starts_at, status, home_score, away_score) VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *"

	err := db.Get(&created, query, providerMatch.MatchID, providerMatch.Provider, providerMatch.ProviderMatchID, providerMatch.StartsAt, providerMatch.Status, providerMatch.HomeScore, providerMatch.AwayScore)
	require.NoError(t, err)

	return created
}

func CreateCheckResultTask(t *testing.T, db *sqlx.DB, task repository.CheckResultTask) repository.CheckResultTask {
	t.Helper()

	// Mirrors the attempt_number column's own DB default, since callers that don't care about it just leave the field at its Go zero value.
	attemptNumber := task.AttemptNumber
	if attemptNumber == 0 {
		attemptNumber = 1
	}

	var created repository.CheckResultTask
	query := "INSERT INTO check_result_tasks (provider_match_id, name, attempt_number, execute_at) VALUES ($1, $2, $3, $4) RETURNING *"

	err := db.Get(&created, query, task.ProviderMatchID, task.Name, attemptNumber, task.ExecuteAt)
	require.NoError(t, err)

	return created
}

func CreateMatch(t *testing.T, db *sqlx.DB, match repository.Match) repository.Match {
	t.Helper()

	var created repository.Match
	query := "INSERT INTO matches (home_team_id, away_team_id, starts_at, result_status, home_score, away_score) VALUES ($1, $2, $3, $4, $5, $6) RETURNING *"

	err := db.Get(&created, query, match.HomeTeamID, match.AwayTeamID, match.StartsAt, match.ResultStatus, match.HomeScore, match.AwayScore)
	require.NoError(t, err)

	return created
}

func CreateSubscription(t *testing.T, db *sqlx.DB, subscription repository.Subscription) repository.Subscription {
	t.Helper()

	var created repository.Subscription
	query := "INSERT INTO subscriptions (match_id, url, key, status) VALUES ($1, $2, $3, $4) RETURNING *"

	err := db.Get(&created, query, subscription.MatchID, subscription.Url, subscription.Key, subscription.Status)
	require.NoError(t, err)

	return created
}

func CreateTeam(t *testing.T, db *sqlx.DB) uint {
	t.Helper()

	var teamID []uint
	teamsCreationQuery := "INSERT INTO teams (id) VALUES (default) RETURNING id"

	err := db.Select(&teamID, teamsCreationQuery)
	require.NoError(t, err)

	return teamID[0]
}

func ListProviderMatches(t *testing.T, db *sqlx.DB) []repository.ProviderMatch {
	t.Helper()

	var providerMatches []repository.ProviderMatch

	err := db.Select(&providerMatches, "SELECT * FROM provider_matches")
	require.NoError(t, err)

	return providerMatches
}

func ListCheckResultTasks(t *testing.T, db *sqlx.DB) []repository.CheckResultTask {
	t.Helper()

	var checkResultTasks []repository.CheckResultTask

	err := db.Select(&checkResultTasks, "SELECT * FROM check_result_tasks")
	require.NoError(t, err)

	return checkResultTasks
}

func ListMatches(t *testing.T, db *sqlx.DB) []repository.Match {
	t.Helper()

	var matches []repository.Match

	err := db.Select(&matches, "SELECT * FROM matches")
	require.NoError(t, err)

	return matches
}

func ListSubscriptionsByMatch(t *testing.T, db *sqlx.DB, matchID uint) []repository.Subscription {
	t.Helper()

	var subs []repository.Subscription

	err := db.Select(&subs, "SELECT * FROM subscriptions WHERE match_id = $1", matchID)
	require.NoError(t, err)

	return subs
}

type TeamSeed struct {
	TeamID         uint
	ProviderTeamID uint
	Alias          string
}
