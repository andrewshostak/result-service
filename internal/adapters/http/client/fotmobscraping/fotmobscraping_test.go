package fotmobscraping_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmobscraping"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmobscraping/mocks"
	"github.com/andrewshostak/result-service/internal/app/models"
	loggerinternal "github.com/andrewshostak/result-service/internal/infra/logger"
	"github.com/andrewshostak/result-service/testutils"
	"github.com/brianvoe/gofakeit/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const userAgent = "golang-app"

func TestClient_GetTeamFixtures(t *testing.T) {
	ctx := context.Background()

	cfg := config.Fotmob{APIBaseURL: gofakeit.URL()}

	teamID := strconv.Itoa(int(gofakeit.Uint32()))
	path := fmt.Sprintf("/en-GB/teams/%s/fixtures/x", teamID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.APIBaseURL+path, nil)
	require.NoError(t, err)
	req.Header.Set("User-Agent", userAgent)

	finished := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.Status = fotmobscraping.Status{
			UTCTime:  gofakeit.Date().Format(time.RFC3339),
			Started:  true,
			Finished: true,
			Reason:   &fotmobscraping.Reason{Short: "FT", ShortKey: "fulltime_short", Long: "Full-Time", LongKey: "finished"},
		}
	})
	ongoing := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.Status = fotmobscraping.Status{
			UTCTime: gofakeit.Date().Format(time.RFC3339),
			Started: true,
			Ongoing: true,
		}
	})
	notStarted := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.Status = fotmobscraping.Status{
			UTCTime: gofakeit.Date().Format(time.RFC3339),
		}
	})
	penalties := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.Status = fotmobscraping.Status{
			UTCTime:  gofakeit.Date().Format(time.RFC3339),
			Started:  true,
			Finished: true,
			Reason:   &fotmobscraping.Reason{Short: "Pen", ShortKey: "penalties_short", Long: "After Penalties", LongKey: "afterpenalties"},
		}
	})
	fixtures := []fotmobscraping.Fixture{finished, ongoing, notStarted, penalties}
	responseBody := testutils.FakeTeamFixturesHTML(teamID, fixtures)

	fixtureWithInvalidTime := testutils.FakeFixture(func(f *fotmobscraping.Fixture) {
		f.Status.UTCTime = "!@#$"
	})
	responseBodyWithInvalidFixture := testutils.FakeTeamFixturesHTML(teamID, []fotmobscraping.Fixture{fixtureWithInvalidTime})

	responseBodyWithoutFallbackKey := testutils.FakeTeamFixturesHTML("some-other-team-id", fixtures)

	const responseBodyWithoutNextData = "<html><body>no data here</body></html>"
	const responseBodyWithInvalidPageProps = `<html><body><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps": not valid json}}</script></body></html>`

	// maxPageBodySize mirrors the unexported limit in fotmobscraping.go.
	const maxPageBodySize = 10 << 20
	responseBodyTooLarge := strings.Repeat("a", maxPageBodySize+1)

	tests := []struct {
		name        string
		httpManager func(t *testing.T) fotmobscraping.HTTPManager
		result      []models.ProviderAPIMatch
		expectedErr error
	}{
		{
			name: "success - it returns matches if response body and status code are correct",
			httpManager: func(t *testing.T) fotmobscraping.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(responseBody))}, nil).
					Once()
				return httpManager
			},
			result: []models.ProviderAPIMatch{
				expectedProviderAPIMatch(t, finished),
				expectedProviderAPIMatch(t, ongoing),
				expectedProviderAPIMatch(t, notStarted),
				expectedProviderAPIMatch(t, penalties),
			},
		},
		{
			name: "it returns an error when fails to make a request",
			httpManager: func(t *testing.T) fotmobscraping.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(nil, errors.New("some error")).
					Once()
				return httpManager
			},
			expectedErr: fmt.Errorf("failed to fetch team fixtures page: failed to send request to get page %s: some error", path),
		},
		{
			name: "it returns an error if response status code is not ok",
			httpManager: func(t *testing.T) fotmobscraping.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil).
					Once()
				return httpManager
			},
			expectedErr: fmt.Errorf("failed to fetch team fixtures page: failed to get page %s, status code %d", path, http.StatusServiceUnavailable),
		},
		{
			name: "it returns an error if __NEXT_DATA__ script is not found",
			httpManager: func(t *testing.T) fotmobscraping.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(responseBodyWithoutNextData))}, nil).
					Once()
				return httpManager
			},
			expectedErr: fmt.Errorf("failed to fetch team fixtures page: __NEXT_DATA__ script not found on page %s, page layout may have changed", path),
		},
		{
			name: "it returns an error if __NEXT_DATA__ content is not valid json",
			httpManager: func(t *testing.T) fotmobscraping.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(responseBodyWithInvalidPageProps))}, nil).
					Once()
				return httpManager
			},
			expectedErr: fmt.Errorf("failed to fetch team fixtures page: failed to decode __NEXT_DATA__ on page %s: invalid character 'o' in literal null (expecting 'u')", path),
		},
		{
			name: "it returns an error if the response body exceeds the size limit",
			httpManager: func(t *testing.T) fotmobscraping.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(responseBodyTooLarge))}, nil).
					Once()
				return httpManager
			},
			expectedErr: fmt.Errorf("failed to fetch team fixtures page: page %s response body exceeds %d bytes limit", path, maxPageBodySize),
		},
		{
			name: "it returns an error if fallback doesn't contain the team key",
			httpManager: func(t *testing.T) fotmobscraping.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(responseBodyWithoutFallbackKey))}, nil).
					Once()
				return httpManager
			},
			expectedErr: fmt.Errorf("team fixtures page props don't contain fallback key team-%s", teamID),
		},
		{
			name: "it returns an error if mapping to domain model fails",
			httpManager: func(t *testing.T) fotmobscraping.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(responseBodyWithInvalidFixture))}, nil).
					Once()
				return httpManager
			},
			expectedErr: fmt.Errorf("failed to map team fixtures to matches: unable to parse match starting time !@#$: parsing time \"!@#$\" as \"2006-01-02T15:04:05Z07:00\": cannot parse \"!@#$\" as \"2006\""),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := loggerinternal.SetupLogger()

			client := fotmobscraping.NewClient(tt.httpManager(t), logger, cfg)

			result, err := client.GetTeamFixtures(ctx, teamID)

			if tt.expectedErr != nil {
				assert.EqualError(t, err, tt.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.result, result)
		})
	}
}

func expectedProviderAPIMatch(t *testing.T, f fotmobscraping.Fixture) models.ProviderAPIMatch {
	t.Helper()

	expectedTime, err := time.Parse(time.RFC3339, f.Status.UTCTime)
	require.NoError(t, err, "failed to parse match starting time")

	var providerStatus *string
	if f.Status.Reason != nil {
		short := f.Status.Reason.Short
		providerStatus = &short
	}

	statusDetails := f.Status.Details()

	return models.ProviderAPIMatch{
		ID:                    f.ID,
		HomeID:                strconv.Itoa(f.Home.ID),
		AwayID:                strconv.Itoa(f.Away.ID),
		HomeScore:             f.Home.Score,
		AwayScore:             f.Away.Score,
		Time:                  expectedTime,
		Status:                fotmobscraping.ToDomainProviderMatchStatus(f.Status),
		ProviderStatus:        providerStatus,
		ProviderStatusDetails: &statusDetails,
	}
}
