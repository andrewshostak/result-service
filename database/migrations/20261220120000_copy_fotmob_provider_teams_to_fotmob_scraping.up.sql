BEGIN;

INSERT INTO provider_teams (team_id, provider, provider_team_id)
SELECT team_id, 'fotmob_scraping', provider_team_id
FROM provider_teams
WHERE provider = 'fotmob';

COMMIT;
