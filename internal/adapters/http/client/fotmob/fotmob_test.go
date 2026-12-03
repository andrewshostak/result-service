package fotmob_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmob"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmob/mocks"
	"github.com/andrewshostak/result-service/internal/app/models"
	loggerinternal "github.com/andrewshostak/result-service/internal/infra/logger"
	"github.com/andrewshostak/result-service/testutils"
	"github.com/brianvoe/gofakeit/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const fakeSignatureHeader = "fake-signature-header"

func TestFotmobClient_GetMatches(t *testing.T) {
	ctx := context.Background()

	cfg := config.Fotmob{
		APIBaseURL: gofakeit.URL(),
	}

	date := gofakeit.Date()

	reqUrl := cfg.APIBaseURL + fmt.Sprintf("/api/data/matches?date=%s&timezone=%s", date.Format(fotmob.DateFormat), url.QueryEscape(fotmob.Timezone))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqUrl, nil)
	require.NoError(t, err)
	req.Header.Set("User-Agent", "golang-app")
	req.Header.Set("x-mas", fakeSignatureHeader)

	league := testutils.FakeClientLeague(func(l *fotmob.League) {
		l.Matches = []fotmob.Match{
			testutils.FakeClientMatch(func(m *fotmob.Match) {
				m.StatusID = 6
			}),
			testutils.FakeClientMatch(func(m *fotmob.Match) {
				m.StatusID = 1
			}),
		}
	})

	response := testutils.FakeMatchesResponse(func(f *fotmob.MatchesResponse) {
		f.Leagues = []fotmob.League{league}
	})
	responseBody, err := json.Marshal(response)
	require.NoError(t, err)

	matchWithInvalidDate := testutils.FakeClientMatch(func(m *fotmob.Match) {
		m.Status.UTCTime = "!@#$"
	})
	responseWithInvalidMatch := testutils.FakeMatchesResponse(func(f *fotmob.MatchesResponse) {
		f.Leagues = []fotmob.League{testutils.FakeClientLeague(func(l *fotmob.League) {
			l.Matches = []fotmob.Match{matchWithInvalidDate}
		})}
	})
	responseBodyWithInvalidMatch, err := json.Marshal(responseWithInvalidMatch)
	require.NoError(t, err)

	tests := []struct {
		name              string
		httpManager       func(t *testing.T) fotmob.HTTPManager
		signatureProvider func(t *testing.T) fotmob.SignatureProvider
		result            []models.ProviderAPIMatch
		expectedErr       error
	}{
		{
			name: "success - it returns matches if response body and status code are correct",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBuffer(responseBody))}, nil).
					Once()
				return httpManager
			},
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Once()
				return provider
			},
			result: []models.ProviderAPIMatch{
				expectedProviderAPIMatch(t, response.Leagues[0].Matches[0]),
				expectedProviderAPIMatch(t, response.Leagues[0].Matches[1]),
			},
		},
		{
			name: "it returns an error when fails to make a request",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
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
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Once()
				return provider
			},
			expectedErr: errors.New("failed to fetch matches by date: failed to send request to get matches by date: some error"),
		},
		{
			name: "it returns an error if response status code is not ok",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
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
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				// Invalidate is deliberately NOT stubbed: a 503 must not trigger the 401-only retry/invalidate path.
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Once()
				return provider
			},
			expectedErr: errors.New(fmt.Sprintf("failed to fetch matches by date: failed to get matches by date, status code %d", http.StatusServiceUnavailable)),
		},
		{
			name: "it returns an error if mapping to domain model fails",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBuffer(responseBodyWithInvalidMatch))}, nil).
					Once()
				return httpManager
			},
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Once()
				return provider
			},
			expectedErr: fmt.Errorf("failed to map fotmob response to matches: unable to parse match starting time !@#$: parsing time \"!@#$\" as \"2006-01-02T15:04:05Z07:00\": cannot parse \"!@#$\" as \"2006\""),
		},
		{
			name: "it retries once and succeeds when fotmob rejects the signature header with a 401",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody}, nil).
					Once()
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBuffer(responseBody))}, nil).
					Once()
				return httpManager
			},
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Twice()
				provider.On("Invalidate").Return().Once()
				return provider
			},
			result: []models.ProviderAPIMatch{
				expectedProviderAPIMatch(t, response.Leagues[0].Matches[0]),
				expectedProviderAPIMatch(t, response.Leagues[0].Matches[1]),
			},
		},
		{
			name: "it returns an error if fotmob still returns 401 after retrying once",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody}, nil).
					Once()
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody}, nil).
					Once()
				return httpManager
			},
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Twice()
				provider.On("Invalidate").Return().Once()
				return provider
			},
			expectedErr: errors.New(fmt.Sprintf("failed to fetch matches by date: failed to get matches by date, status code %d", http.StatusUnauthorized)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := loggerinternal.SetupLogger()

			client := fotmob.NewFotmobClient(tt.httpManager(t), logger, cfg, tt.signatureProvider(t))

			result, err := client.GetMatches(ctx, date)

			if tt.expectedErr != nil {
				assert.EqualError(t, err, tt.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.result, result)
		})
	}
}

func TestFotmobClient_GetTeams(t *testing.T) {
	ctx := context.Background()

	cfg := config.Fotmob{
		APIBaseURL: gofakeit.URL(),
	}

	date := gofakeit.Date()

	reqUrl := cfg.APIBaseURL + fmt.Sprintf("/api/data/matches?date=%s&timezone=%s", date.Format(fotmob.DateFormat), url.QueryEscape(fotmob.Timezone))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqUrl, nil)
	require.NoError(t, err)
	req.Header.Set("User-Agent", "golang-app")
	req.Header.Set("x-mas", fakeSignatureHeader)

	league := testutils.FakeClientLeague(func(l *fotmob.League) {
		l.Matches = []fotmob.Match{
			testutils.FakeClientMatch(),
			testutils.FakeClientMatch(),
		}
	})

	response := testutils.FakeMatchesResponse(func(f *fotmob.MatchesResponse) {
		f.Leagues = []fotmob.League{league}
	})
	responseBody, err := json.Marshal(response)
	require.NoError(t, err)

	tests := []struct {
		name              string
		httpManager       func(t *testing.T) fotmob.HTTPManager
		signatureProvider func(t *testing.T) fotmob.SignatureProvider
		result            []models.ProviderAPITeam
		expectedErr       error
	}{
		{
			name: "success - it returns teams if response body and status code are correct",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool {
						return testutils.CompareRequest(t, req, actual)
					})).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBuffer(responseBody))}, nil).
					Once()
				return httpManager
			},
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Once()
				return provider
			},
			result: expectedProviderAPITeams(response),
		},
		{
			name: "it returns an error when fails to make a request",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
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
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Once()
				return provider
			},
			expectedErr: errors.New("failed to fetch matches by date: failed to send request to get matches by date: some error"),
		},
		{
			name: "it returns an error if response status code is not ok",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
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
			signatureProvider: func(t *testing.T) fotmob.SignatureProvider {
				t.Helper()
				provider := mocks.NewSignatureProvider(t)
				provider.On("Header", ctx, req.URL.RequestURI()).Return(fakeSignatureHeader, nil).Once()
				return provider
			},
			expectedErr: errors.New(fmt.Sprintf("failed to fetch matches by date: failed to get matches by date, status code %d", http.StatusServiceUnavailable)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := loggerinternal.SetupLogger()

			client := fotmob.NewFotmobClient(tt.httpManager(t), logger, cfg, tt.signatureProvider(t))

			result, err := client.GetTeams(ctx, date)

			if tt.expectedErr != nil {
				assert.EqualError(t, err, tt.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.result, result)
		})
	}
}

func expectedProviderAPITeams(response fotmob.MatchesResponse) []models.ProviderAPITeam {
	var teams []models.ProviderAPITeam
	seen := make(map[int]bool)

	for _, league := range response.Leagues {
		for _, m := range league.Matches {
			if !seen[m.Home.ID] {
				seen[m.Home.ID] = true
				teams = append(teams, models.ProviderAPITeam{
					ID:          m.Home.ID,
					Name:        m.Home.Name,
					LeagueNames: []string{league.Name, league.ParentLeagueName},
					CountryCode: league.Ccode,
				})
			}
			if !seen[m.Away.ID] {
				seen[m.Away.ID] = true
				teams = append(teams, models.ProviderAPITeam{
					ID:          m.Away.ID,
					Name:        m.Away.Name,
					LeagueNames: []string{league.Name, league.ParentLeagueName},
					CountryCode: league.Ccode,
				})
			}
		}
	}

	return teams
}

func expectedProviderAPIMatch(t *testing.T, match fotmob.Match) models.ProviderAPIMatch {
	t.Helper()

	expectedTime, err := time.Parse(time.RFC3339, match.Status.UTCTime)
	require.NoError(t, err, "failed to parse match starting time")

	status := fmt.Sprintf("%d", match.StatusID)
	statusDetails := match.Status.Details()

	return models.ProviderAPIMatch{
		ID:                    match.ID,
		HomeID:                strconv.Itoa(match.Home.ID),
		AwayID:                strconv.Itoa(match.Away.ID),
		HomeScore:             match.Home.Score,
		AwayScore:             match.Away.Score,
		Time:                  expectedTime,
		Status:                fotmob.ToDomainProviderMatchStatus(match.StatusID),
		ProviderStatus:        &status,
		ProviderStatusDetails: &statusDetails,
	}
}
