//go:build functional

package functionaltests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmobscraping"
	"github.com/andrewshostak/result-service/internal/adapters/http/server/handler"
	"github.com/andrewshostak/result-service/internal/adapters/repository"
	"github.com/andrewshostak/result-service/internal/app/models"
	"github.com/andrewshostak/result-service/testutils"
	"github.com/brianvoe/gofakeit/v6"
)

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_InvalidPayload() {
	requestPayload := handler.TriggerProviderResultCheckRequest{}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusBadRequest, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	s.Require().NoError(err)

	var response handler.ErrorResponse
	err = json.Unmarshal(body, &response)
	s.Require().NoError(err)
	s.Contains(response.Error, "required")
	s.Equal(string(models.CodeInvalidRequest), response.Code)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_ProviderMatchNotFound() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	match := testutils.CreateMatch(s.T(), s.db, repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	})
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.StartsAt = match.StartsAt
	}))

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID + 1}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusBadRequest, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	s.Require().NoError(err)

	var response handler.ErrorResponse
	err = json.Unmarshal(body, &response)
	s.Require().NoError(err)
	s.Equal("failed to get provider match by id: provider match not found: record not found", response.Error)
	s.Equal(string(models.CodeResourceNotFound), response.Code)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_ProviderMatchAlreadyFinal() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	match := testutils.CreateMatch(s.T(), s.db, repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Cancelled),
	})
	// Status is already final (cancelled), so the check should skip calling the provider entirely
	// and go straight to reconciling - nothing here mocks the provider's HTTP endpoint, so a call
	// to it would fail the test.
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchCancelled)
	}))

	subscription := testutils.CreateSubscription(s.T(), s.db, testutils.FakeRepositorySubscription(func(sub *repository.Subscription) {
		sub.MatchID = match.ID
		sub.Url = gofakeit.URL()
		sub.Key = encryptSubscriptionKey(s.T(), gofakeit.UUID())
		sub.Status = string(models.PendingSub)
	}))

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusNoContent, resp.StatusCode)

	// Already cancelled before the call, and still the only provider match - reconciling re-confirms
	// the same outcome without touching Match, ProviderMatch, or the subscription.
	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{match}, matches)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)
	s.Equal([]repository.ProviderMatch{providerMatch}, providerMatches)

	subscriptions := testutils.ListSubscriptionsByMatch(s.T(), s.db, match.ID)
	s.Equal([]repository.Subscription{subscription}, subscriptions)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_ProviderAPIReturnsError() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))
	path := fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID)

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, path,
		testutils.WithStatusCode(http.StatusInternalServerError),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(`internal server error`),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusInternalServerError, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	s.Require().NoError(err)

	var response handler.ErrorResponse
	err = json.Unmarshal(body, &response)
	s.Require().NoError(err)
	s.Equal(fmt.Sprintf("failed to get match from provider api for match %d (provider match %d): failed to get team fixtures: failed to fetch team fixtures page: failed to get page %s, status code 500", match.ID, providerMatch.ID, path), response.Error)
	s.Equal(string(models.CodeInternalServerError), response.Code)

	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{match}, matches)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_ProviderAPIReturnsInvalidResponseBody() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))
	path := fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID)

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, path,
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(`<html><body><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps": !@#!@#}}</script></body></html>`),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusInternalServerError, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	s.Require().NoError(err)

	var response handler.ErrorResponse
	err = json.Unmarshal(body, &response)
	s.Require().NoError(err)
	s.Equal(fmt.Sprintf("failed to get match from provider api for match %d (provider match %d): failed to get team fixtures: failed to fetch team fixtures page: failed to decode __NEXT_DATA__ on page %s: invalid character '!' looking for beginning of value", match.ID, providerMatch.ID, path), response.Error)
	s.Equal(string(models.CodeInternalServerError), response.Code)

	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{match}, matches)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_MatchNotFoundInProviderAPI() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(testutils.FakeTeamFixturesHTML(homeProviderTeamID, []fotmobscraping.Fixture{})),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusNoContent, resp.StatusCode)

	// Not found doesn't imply cancelled anymore - with a single provider giving up, there's
	// nothing left to confirm either outcome, so the match is exhausted, not cancelled.
	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{
		{
			ID:           match.ID,
			HomeTeamID:   match.HomeTeamID,
			AwayTeamID:   match.AwayTeamID,
			StartsAt:     match.StartsAt,
			ResultStatus: string(models.Exhausted),
			CreatedAt:    match.CreatedAt,
			UpdatedAt:    matches[0].UpdatedAt,
		},
	}, matches)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)
	s.Equal([]repository.ProviderMatch{
		{
			ID:              providerMatch.ID,
			MatchID:         match.ID,
			Provider:        "fotmob_scraping",
			ProviderMatchID: providerMatch.ProviderMatchID,
			StartsAt:        providerMatch.StartsAt,
			HomeScore:       providerMatch.HomeScore,
			AwayScore:       providerMatch.AwayScore,
			Status:          string(models.StatusMatchUnknown),
			ProviderStatus:  providerMatch.ProviderStatus,
			CreatedAt:       providerMatch.CreatedAt,
			UpdatedAt:       providerMatches[0].UpdatedAt,
		},
	}, providerMatches)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_MatchCancelledByProvider() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)
	providerMatchID := uint(gofakeit.Uint32())
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.ProviderMatchID = fmt.Sprintf("%d", providerMatchID)
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	fixture := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.ID = providerMatchID
		f.Home.ID = int(teamSeeds[0].ProviderTeamID)
		f.Away.ID = int(teamSeeds[1].ProviderTeamID)
		f.Status = fotmobscraping.Status{
			UTCTime:   match.StartsAt.UTC().Format(time.RFC3339),
			Cancelled: true,
			Reason:    &fotmobscraping.Reason{Short: "Canc.", ShortKey: "cancelled_short", Long: "Cancelled", LongKey: "cancelled"},
		}
	})

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(testutils.FakeTeamFixturesHTML(homeProviderTeamID, []fotmobscraping.Fixture{fixture})),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusNoContent, resp.StatusCode)

	// A confident provider cancellation reconciles the match to cancelled.
	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{
		{
			ID:           match.ID,
			HomeTeamID:   match.HomeTeamID,
			AwayTeamID:   match.AwayTeamID,
			StartsAt:     match.StartsAt,
			ResultStatus: string(models.Cancelled),
			CreatedAt:    match.CreatedAt,
			UpdatedAt:    matches[0].UpdatedAt,
		},
	}, matches)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)
	providerStatus := "Canc."
	s.Equal([]repository.ProviderMatch{
		{
			ID:              providerMatch.ID,
			MatchID:         match.ID,
			Provider:        "fotmob_scraping",
			ProviderMatchID: fmt.Sprintf("%d", providerMatchID),
			StartsAt:        match.StartsAt.Truncate(time.Second),
			HomeScore:       fixture.Home.Score,
			AwayScore:       fixture.Away.Score,
			Status:          string(models.StatusMatchCancelled),
			ProviderStatus:  &providerStatus,
			CreatedAt:       providerMatch.CreatedAt,
			UpdatedAt:       providerMatches[0].UpdatedAt,
		},
	}, providerMatches)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_MatchNotFinished() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)

	providerMatchID := uint(gofakeit.Uint32())
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.ProviderMatchID = fmt.Sprintf("%d", providerMatchID)
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	_ = testutils.CreateSubscription(s.T(), s.db, testutils.FakeRepositorySubscription(func(sub *repository.Subscription) {
		sub.MatchID = match.ID
		sub.Url = gofakeit.URL()
		sub.Key = encryptSubscriptionKey(s.T(), gofakeit.UUID())
	}))

	checkResultTask := testutils.CreateCheckResultTask(s.T(), s.db, repository.CheckResultTask{
		ProviderMatchID: &providerMatch.ID,
		ExecuteAt:       match.StartsAt.Add(115 * time.Minute),
	})

	fixture := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.ID = providerMatchID
		f.Home.ID = int(teamSeeds[0].ProviderTeamID)
		f.Away.ID = int(teamSeeds[1].ProviderTeamID)
		f.Status = fotmobscraping.Status{
			UTCTime: match.StartsAt.UTC().Format(time.RFC3339),
			Started: true,
		}
	})

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(testutils.FakeTeamFixturesHTML(homeProviderTeamID, []fotmobscraping.Fixture{fixture})),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusNoContent, resp.StatusCode)

	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{
		{
			ID:           match.ID,
			HomeTeamID:   match.HomeTeamID,
			AwayTeamID:   match.AwayTeamID,
			StartsAt:     match.StartsAt,
			ResultStatus: string(models.Pending),
			CreatedAt:    match.CreatedAt,
			UpdatedAt:    match.UpdatedAt,
		},
	}, matches)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)

	checkResultTasks := testutils.ListCheckResultTasks(s.T(), s.db)
	s.Equal([]repository.CheckResultTask{
		{
			ID:              checkResultTask.ID,
			ProviderMatchID: &providerMatch.ID,
			Name:            fmt.Sprintf("projects/test-project/locations/europe-west3/queues/check-result/tasks/provider-match-%d-attempt-2", providerMatch.ID),
			AttemptNumber:   checkResultTask.AttemptNumber + 1,
			ExecuteAt:       checkResultTask.ExecuteAt.Add(5 * time.Minute),
			CreatedAt:       checkResultTask.CreatedAt,
			UpdatedAt:       checkResultTasks[0].UpdatedAt,
		},
	}, checkResultTasks)

	s.Equal([]repository.ProviderMatch{
		{
			ID:              providerMatch.ID,
			MatchID:         match.ID,
			Provider:        "fotmob_scraping",
			ProviderMatchID: fmt.Sprintf("%d", providerMatchID),
			StartsAt:        match.StartsAt.Truncate(time.Second),
			HomeScore:       fixture.Home.Score,
			AwayScore:       fixture.Away.Score,
			Status:          string(models.StatusMatchInProgress),
			ProviderStatus:  nil,
			CreatedAt:       providerMatch.CreatedAt,
			UpdatedAt:       providerMatches[0].UpdatedAt,
		},
	}, providerMatches)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_MatchNotFinishedAndCheckResultTaskNotFound() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)

	providerMatchID := uint(gofakeit.Uint32())
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.ProviderMatchID = fmt.Sprintf("%d", providerMatchID)
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	_ = testutils.CreateSubscription(s.T(), s.db, testutils.FakeRepositorySubscription(func(sub *repository.Subscription) {
		sub.MatchID = match.ID
		sub.Url = gofakeit.URL()
		sub.Key = encryptSubscriptionKey(s.T(), gofakeit.UUID())
	}))

	fixture := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.ID = providerMatchID
		f.Home.ID = int(teamSeeds[0].ProviderTeamID)
		f.Away.ID = int(teamSeeds[1].ProviderTeamID)
		f.Status = fotmobscraping.Status{
			UTCTime: match.StartsAt.UTC().Format(time.RFC3339),
			Started: true,
		}
	})

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(testutils.FakeTeamFixturesHTML(homeProviderTeamID, []fotmobscraping.Fixture{fixture})),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusInternalServerError, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	s.Require().NoError(err)

	var response handler.ErrorResponse
	err = json.Unmarshal(body, &response)
	s.Require().NoError(err)
	s.Equal("match relation result check task doesn't exist", response.Error)
	s.Equal(string(models.CodeInternalServerError), response.Code)

	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{
		{
			ID:           match.ID,
			HomeTeamID:   match.HomeTeamID,
			AwayTeamID:   match.AwayTeamID,
			StartsAt:     match.StartsAt,
			ResultStatus: string(models.Pending),
			CreatedAt:    match.CreatedAt,
			UpdatedAt:    match.UpdatedAt,
		},
	}, matches)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)
	s.Equal([]repository.ProviderMatch{
		{
			ID:              providerMatch.ID,
			MatchID:         match.ID,
			Provider:        "fotmob_scraping",
			ProviderMatchID: fmt.Sprintf("%d", providerMatchID),
			StartsAt:        match.StartsAt.Truncate(time.Second),
			HomeScore:       fixture.Home.Score,
			AwayScore:       fixture.Away.Score,
			Status:          string(models.StatusMatchInProgress),
			ProviderStatus:  nil,
			CreatedAt:       providerMatch.CreatedAt,
			UpdatedAt:       providerMatches[0].UpdatedAt,
		},
	}, providerMatches)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_MatchNotStarted() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)

	providerMatchID := uint(gofakeit.Uint32())
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.ProviderMatchID = fmt.Sprintf("%d", providerMatchID)
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	_ = testutils.CreateSubscription(s.T(), s.db, testutils.FakeRepositorySubscription(func(sub *repository.Subscription) {
		sub.MatchID = match.ID
		sub.Url = gofakeit.URL()
		sub.Key = encryptSubscriptionKey(s.T(), gofakeit.UUID())
	}))

	checkResultTask := testutils.CreateCheckResultTask(s.T(), s.db, repository.CheckResultTask{
		ProviderMatchID: &providerMatch.ID,
		ExecuteAt:       match.StartsAt.Add(115 * time.Minute),
	})

	// No Started/Finished/Cancelled set, so the provider reports the match hasn't kicked off yet.
	fixture := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.ID = providerMatchID
		f.Home.ID = int(teamSeeds[0].ProviderTeamID)
		f.Away.ID = int(teamSeeds[1].ProviderTeamID)
		f.Status = fotmobscraping.Status{
			UTCTime: match.StartsAt.UTC().Format(time.RFC3339),
		}
	})

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(testutils.FakeTeamFixturesHTML(homeProviderTeamID, []fotmobscraping.Fixture{fixture})),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusNoContent, resp.StatusCode)

	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{
		{
			ID:           match.ID,
			HomeTeamID:   match.HomeTeamID,
			AwayTeamID:   match.AwayTeamID,
			StartsAt:     match.StartsAt,
			ResultStatus: string(models.Pending),
			CreatedAt:    match.CreatedAt,
			UpdatedAt:    match.UpdatedAt,
		},
	}, matches)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)
	s.Equal([]repository.ProviderMatch{
		{
			ID:              providerMatch.ID,
			MatchID:         match.ID,
			Provider:        "fotmob_scraping",
			ProviderMatchID: fmt.Sprintf("%d", providerMatchID),
			StartsAt:        match.StartsAt.Truncate(time.Second),
			HomeScore:       fixture.Home.Score,
			AwayScore:       fixture.Away.Score,
			Status:          string(models.StatusMatchNotStarted),
			ProviderStatus:  nil,
			CreatedAt:       providerMatch.CreatedAt,
			UpdatedAt:       providerMatches[0].UpdatedAt,
		},
	}, providerMatches)

	checkResultTasks := testutils.ListCheckResultTasks(s.T(), s.db)
	s.Require().Len(checkResultTasks, 1)
	s.Equal(repository.CheckResultTask{
		ID:              checkResultTask.ID,
		ProviderMatchID: &providerMatch.ID,
		Name:            fmt.Sprintf("projects/test-project/locations/europe-west3/queues/check-result/tasks/provider-match-%d-attempt-2", providerMatch.ID),
		AttemptNumber:   checkResultTask.AttemptNumber + 1,
		ExecuteAt:       checkResultTasks[0].ExecuteAt,
		CreatedAt:       checkResultTask.CreatedAt,
		UpdatedAt:       checkResultTasks[0].UpdatedAt,
	}, checkResultTasks[0])
	// Rescheduled off now, not off the original kickoff time like the in-play case does.
	s.WithinDuration(time.Now().Add(115*time.Minute), checkResultTasks[0].ExecuteAt, 5*time.Second)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_MatchNotStartedAndCheckResultTaskNotFound() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)

	providerMatchID := uint(gofakeit.Uint32())
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.ProviderMatchID = fmt.Sprintf("%d", providerMatchID)
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	_ = testutils.CreateSubscription(s.T(), s.db, testutils.FakeRepositorySubscription(func(sub *repository.Subscription) {
		sub.MatchID = match.ID
		sub.Url = gofakeit.URL()
		sub.Key = encryptSubscriptionKey(s.T(), gofakeit.UUID())
	}))

	// No check result task seeded for this provider match - on purpose.
	fixture := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.ID = providerMatchID
		f.Home.ID = int(teamSeeds[0].ProviderTeamID)
		f.Away.ID = int(teamSeeds[1].ProviderTeamID)
		f.Status = fotmobscraping.Status{
			UTCTime: match.StartsAt.UTC().Format(time.RFC3339),
		}
	})

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(testutils.FakeTeamFixturesHTML(homeProviderTeamID, []fotmobscraping.Fixture{fixture})),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusInternalServerError, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	s.Require().NoError(err)

	var response handler.ErrorResponse
	err = json.Unmarshal(body, &response)
	s.Require().NoError(err)
	s.Equal("match relation result check task doesn't exist", response.Error)
	s.Equal(string(models.CodeInternalServerError), response.Code)

	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{
		{
			ID:           match.ID,
			HomeTeamID:   match.HomeTeamID,
			AwayTeamID:   match.AwayTeamID,
			StartsAt:     match.StartsAt,
			ResultStatus: string(models.Pending),
			CreatedAt:    match.CreatedAt,
			UpdatedAt:    match.UpdatedAt,
		},
	}, matches)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)
	s.Equal([]repository.ProviderMatch{
		{
			ID:              providerMatch.ID,
			MatchID:         match.ID,
			Provider:        "fotmob_scraping",
			ProviderMatchID: fmt.Sprintf("%d", providerMatchID),
			StartsAt:        match.StartsAt.Truncate(time.Second),
			HomeScore:       fixture.Home.Score,
			AwayScore:       fixture.Away.Score,
			Status:          string(models.StatusMatchNotStarted),
			ProviderStatus:  nil,
			CreatedAt:       providerMatch.CreatedAt,
			UpdatedAt:       providerMatches[0].UpdatedAt,
		},
	}, providerMatches)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_MaxRetriesReached() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)

	providerMatchID := uint(gofakeit.Uint32())
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.ProviderMatchID = fmt.Sprintf("%d", providerMatchID)
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	// MAX_RETRIES defaults to 75 - attempt 75 is the last one allowed, so this check's reschedule
	// attempt (76) is the one that gives up.
	testutils.CreateCheckResultTask(s.T(), s.db, repository.CheckResultTask{
		ProviderMatchID: &providerMatch.ID,
		AttemptNumber:   75,
		ExecuteAt:       match.StartsAt.Add(115 * time.Minute),
	})

	fixture := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.ID = providerMatchID
		f.Home.ID = int(teamSeeds[0].ProviderTeamID)
		f.Away.ID = int(teamSeeds[1].ProviderTeamID)
		f.Status = fotmobscraping.Status{
			UTCTime: match.StartsAt.UTC().Format(time.RFC3339),
			Started: true,
		}
	})

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(testutils.FakeTeamFixturesHTML(homeProviderTeamID, []fotmobscraping.Fixture{fixture})),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusNoContent, resp.StatusCode)

	// Gave up on the only provider, so there's nothing left to confirm either outcome - exhausted.
	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{
		{
			ID:           match.ID,
			HomeTeamID:   match.HomeTeamID,
			AwayTeamID:   match.AwayTeamID,
			StartsAt:     match.StartsAt,
			ResultStatus: string(models.Exhausted),
			CreatedAt:    match.CreatedAt,
			UpdatedAt:    matches[0].UpdatedAt,
		},
	}, matches)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)
	s.Equal([]repository.ProviderMatch{
		{
			ID:              providerMatch.ID,
			MatchID:         match.ID,
			Provider:        "fotmob_scraping",
			ProviderMatchID: fmt.Sprintf("%d", providerMatchID),
			StartsAt:        match.StartsAt.Truncate(time.Second),
			HomeScore:       fixture.Home.Score,
			AwayScore:       fixture.Away.Score,
			Status:          string(models.StatusMatchUnknown),
			ProviderStatus:  nil,
			CreatedAt:       providerMatch.CreatedAt,
			UpdatedAt:       providerMatches[0].UpdatedAt,
		},
	}, providerMatches)
}

func (s *FunctionalTestSuite) TestTriggerProviderResultCheck_MatchFinished() {
	teamSeeds := testutils.SetupTeamsWithRelations(s.T(), s.db)

	matchToCreate := repository.Match{
		StartsAt:     testutils.RandomFutureDate(s.T()),
		HomeTeamID:   uint(teamSeeds[0].TeamID),
		AwayTeamID:   uint(teamSeeds[1].TeamID),
		ResultStatus: string(models.Pending),
	}
	match := testutils.CreateMatch(s.T(), s.db, matchToCreate)

	providerMatchID := uint(gofakeit.Uint32())
	providerMatch := testutils.CreateProviderMatch(s.T(), s.db, testutils.FakeRepositoryProviderMatch(func(pm *repository.ProviderMatch) {
		pm.MatchID = match.ID
		pm.ProviderMatchID = fmt.Sprintf("%d", providerMatchID)
		pm.StartsAt = match.StartsAt
		pm.Status = string(models.StatusMatchNotStarted)
	}))

	subscription := testutils.CreateSubscription(s.T(), s.db, testutils.FakeRepositorySubscription(func(sub *repository.Subscription) {
		sub.MatchID = match.ID
		sub.Url = gofakeit.URL()
		sub.Key = encryptSubscriptionKey(s.T(), gofakeit.UUID())
		sub.Status = string(models.PendingSub)
	}))

	checkResultTask := testutils.CreateCheckResultTask(s.T(), s.db, repository.CheckResultTask{
		ProviderMatchID: &providerMatch.ID,
		ExecuteAt:       match.StartsAt.Add(115 * time.Minute),
	})

	fixture := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.ID = providerMatchID
		f.Home.ID = int(teamSeeds[0].ProviderTeamID)
		f.Away.ID = int(teamSeeds[1].ProviderTeamID)
		f.Status = fotmobscraping.Status{
			UTCTime:  match.StartsAt.UTC().Format(time.RFC3339),
			Started:  true,
			Finished: true,
			Reason:   &fotmobscraping.Reason{Short: "FT", ShortKey: "fulltime_short", Long: "Full-Time", LongKey: "finished"},
		}
	})

	homeProviderTeamID := strconv.Itoa(int(teamSeeds[0].ProviderTeamID))

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, fmt.Sprintf("/en-GB/teams/%s/fixtures/x", homeProviderTeamID),
		testutils.WithRequestHeaders(http.Header{"User-Agent": {"golang-app"}}),
		testutils.WithResponseBody(testutils.FakeTeamFixturesHTML(homeProviderTeamID, []fotmobscraping.Fixture{fixture})),
	)

	requestPayload := handler.TriggerProviderResultCheckRequest{ProviderMatchID: providerMatch.ID}

	requestBody, err := json.Marshal(&requestPayload)
	s.Require().NoError(err)

	url := s.apiBaseURL + "/v1/triggers/provider-result-checks"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(requestBody))
	s.Require().NoError(err)
	req.Header.Add("Authorization", "Bearer anything")

	resp, err := s.httpClient.Do(req)
	s.Require().NoError(err)

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	s.Require().Equal(http.StatusNoContent, resp.StatusCode)

	matches := testutils.ListMatches(s.T(), s.db)
	s.Equal([]repository.Match{
		{
			ID:           match.ID,
			HomeTeamID:   match.HomeTeamID,
			AwayTeamID:   match.AwayTeamID,
			StartsAt:     match.StartsAt,
			ResultStatus: string(models.Resolved),
			HomeScore:    &fixture.Home.Score,
			AwayScore:    &fixture.Away.Score,
			CreatedAt:    match.CreatedAt,
			UpdatedAt:    matches[0].UpdatedAt,
		},
	}, matches)

	checkResultTasks := testutils.ListCheckResultTasks(s.T(), s.db)
	s.Equal([]repository.CheckResultTask{
		{
			ID:              checkResultTask.ID,
			ProviderMatchID: checkResultTask.ProviderMatchID,
			Name:            checkResultTask.Name,
			AttemptNumber:   checkResultTask.AttemptNumber,
			ExecuteAt:       checkResultTask.ExecuteAt,
			CreatedAt:       checkResultTask.CreatedAt,
			UpdatedAt:       checkResultTasks[0].UpdatedAt,
		},
	}, checkResultTasks)

	providerMatches := testutils.ListProviderMatches(s.T(), s.db)
	providerStatus := "FT"
	s.Equal([]repository.ProviderMatch{
		{
			ID:              providerMatch.ID,
			MatchID:         match.ID,
			Provider:        "fotmob_scraping",
			ProviderMatchID: fmt.Sprintf("%d", providerMatchID),
			StartsAt:        match.StartsAt.Truncate(time.Second),
			HomeScore:       fixture.Home.Score,
			AwayScore:       fixture.Away.Score,
			Status:          string(models.StatusMatchFinished),
			ProviderStatus:  &providerStatus,
			CreatedAt:       providerMatch.CreatedAt,
			UpdatedAt:       providerMatches[0].UpdatedAt,
		},
	}, providerMatches)

	// ScheduleSubscriberNotification was called successfully - the status only flips once the
	// scheduled task is actually delivered and processed, so it's still pending here.
	subscriptions := testutils.ListSubscriptionsByMatch(s.T(), s.db, match.ID)
	s.Equal([]repository.Subscription{subscription}, subscriptions)
}
