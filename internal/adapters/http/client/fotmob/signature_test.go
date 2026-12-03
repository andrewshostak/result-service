package fotmob_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmob"
	"github.com/andrewshostak/result-service/internal/adapters/http/client/fotmob/mocks"
	loggerinternal "github.com/andrewshostak/result-service/internal/infra/logger"
	"github.com/andrewshostak/result-service/testutils"
	"github.com/brianvoe/gofakeit/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestSignatureProvider_Header(t *testing.T) {
	ctx := context.Background()

	cfg := config.Fotmob{APIBaseURL: gofakeit.URL()}
	logger := loggerinternal.SetupLogger()

	scriptURL := gofakeit.URL() + "/_next/static/chunks/pages/_app-test123.js"
	buildTime := gofakeit.Regex("[0-9]{13}")
	foo := "production:" + gofakeit.Regex("[0-9a-f]{40}")
	suffix := gofakeit.Regex("[0-9a-f]{64}")

	htmlFixture := `<script src="` + scriptURL + `" defer="" crossorigin="anonymous"></script>`
	jsFixture := testutils.FakeAppScript(buildTime, foo, suffix)

	t.Run("success - it fetches, extracts and signs using the real request uri and a fresh timestamp", func(t *testing.T) {
		httpManager := mocks.NewHTTPManager(t)
		httpManager.
			On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })).
			Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(htmlFixture))}, nil).
			Once()
		httpManager.
			On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == scriptURL })).
			Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(jsFixture))}, nil).
			Once()

		provider := fotmob.NewSignatureProvider(httpManager, logger, cfg)

		requestURI := "/api/data/matches?date=20260101&timezone=UTC"
		before := time.Now().UnixMilli()
		header, err := provider.Header(ctx, requestURI)
		require.NoError(t, err)

		decoded, err := base64.StdEncoding.DecodeString(header)
		require.NoError(t, err)

		var payload testSignaturePayload
		require.NoError(t, json.Unmarshal(decoded, &payload))
		assert.Equal(t, requestURI, payload.Body.URL)
		assert.Equal(t, foo, payload.Body.Foo)
		assert.Equal(t, buildTime, payload.Body.BuildTime)
		assert.GreaterOrEqual(t, payload.Body.Code, before)
		assert.LessOrEqual(t, payload.Body.Code, time.Now().UnixMilli())

		assert.Equal(t, expectedSignatureHeader(t, requestURI, payload.Body.Code, foo, buildTime, suffix), header)
	})

	t.Run("it fetches the ingredients only once and reuses them across multiple calls", func(t *testing.T) {
		httpManager := mocks.NewHTTPManager(t)
		httpManager.
			On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })).
			Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(htmlFixture))}, nil).
			Once()
		httpManager.
			On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == scriptURL })).
			Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(jsFixture))}, nil).
			Once()

		provider := fotmob.NewSignatureProvider(httpManager, logger, cfg)

		for i := 0; i < 3; i++ {
			_, err := provider.Header(ctx, "/api/data/matches?date=2026010"+string(rune('1'+i))+"&timezone=UTC")
			require.NoError(t, err)
		}
	})

	t.Run("it serializes concurrent callers so ingredients are fetched exactly once", func(t *testing.T) {
		httpManager := mocks.NewHTTPManager(t)
		httpManager.
			On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })).
			Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(htmlFixture))}, nil).
			Once()
		httpManager.
			On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == scriptURL })).
			Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(jsFixture))}, nil).
			Once()

		provider := fotmob.NewSignatureProvider(httpManager, logger, cfg)

		const goroutines = 20
		var wg sync.WaitGroup
		errs := make([]error, goroutines)
		for i := 0; i < goroutines; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, errs[i] = provider.Header(ctx, "/api/data/matches?date=20260101&timezone=UTC")
			}(i)
		}
		wg.Wait()

		for _, err := range errs {
			assert.NoError(t, err)
		}
	})

	errorTests := []struct {
		name        string
		httpManager func(t *testing.T) fotmob.HTTPManager
		expectedErr string
	}{
		{
			name: "it returns an error if fetching the homepage fails",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })).
					Return(nil, errors.New("some error")).
					Once()
				return httpManager
			},
			expectedErr: "failed to get signature ingredients: failed to fetch fotmob homepage: failed to send request: some error",
		},
		{
			name: "it returns an error if the homepage returns a non-200 status code",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })).
					Return(&http.Response{StatusCode: http.StatusInternalServerError, Body: http.NoBody}, nil).
					Once()
				return httpManager
			},
			expectedErr: "failed to get signature ingredients: failed to fetch fotmob homepage: unexpected status code 500",
		},
		{
			name: "it returns an error if no script tag is found on the homepage",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("<html></html>"))}, nil).
					Once()
				return httpManager
			},
			expectedErr: "failed to get signature ingredients: fotmob app script tag not found in homepage html",
		},
		{
			name: "it returns an error if fetching the app script fails",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(htmlFixture))}, nil).
					Once()
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == scriptURL })).
					Return(nil, errors.New("some error")).
					Once()
				return httpManager
			},
			expectedErr: "failed to get signature ingredients: failed to fetch fotmob app script: failed to send request: some error",
		},
		{
			name: "it returns an error if the ingredients cannot be extracted from the app script",
			httpManager: func(t *testing.T) fotmob.HTTPManager {
				t.Helper()
				httpManager := mocks.NewHTTPManager(t)
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(htmlFixture))}, nil).
					Once()
				httpManager.
					On("Do", mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == scriptURL })).
					Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("no relevant marker present here at all"))}, nil).
					Once()
				return httpManager
			},
			expectedErr: "failed to get signature ingredients: signature marker not found in fotmob app script",
		},
	}

	for _, tt := range errorTests {
		t.Run(tt.name, func(t *testing.T) {
			provider := fotmob.NewSignatureProvider(tt.httpManager(t), logger, cfg)

			_, err := provider.Header(ctx, "/api/data/matches")
			assert.EqualError(t, err, tt.expectedErr)
		})
	}
}

func TestSignatureProvider_Invalidate(t *testing.T) {
	ctx := context.Background()

	scriptURL := gofakeit.URL() + "/_next/static/chunks/pages/_app-test123.js"
	htmlFixture := `<script src="` + scriptURL + `" defer="" crossorigin="anonymous"></script>`
	jsFixture := testutils.FakeAppScript(gofakeit.Regex("[0-9]{13}"), "production:"+gofakeit.Regex("[0-9a-f]{40}"), gofakeit.Regex("[0-9a-f]{64}"))

	cfg := config.Fotmob{APIBaseURL: gofakeit.URL()}
	logger := loggerinternal.SetupLogger()

	httpManager := mocks.NewHTTPManager(t)
	homepageMatcher := mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == cfg.APIBaseURL })
	scriptMatcher := mock.MatchedBy(func(actual *http.Request) bool { return actual.URL.String() == scriptURL })

	httpManager.On("Do", homepageMatcher).Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(htmlFixture))}, nil).Once()
	httpManager.On("Do", scriptMatcher).Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(jsFixture))}, nil).Once()
	// second cycle, expected after Invalidate()
	httpManager.On("Do", homepageMatcher).Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(htmlFixture))}, nil).Once()
	httpManager.On("Do", scriptMatcher).Return(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(jsFixture))}, nil).Once()

	provider := fotmob.NewSignatureProvider(httpManager, logger, cfg)

	_, err := provider.Header(ctx, "/api/data/matches")
	require.NoError(t, err)

	provider.Invalidate()

	_, err = provider.Header(ctx, "/api/data/matches")
	require.NoError(t, err)
}

type testSignatureBody struct {
	URL       string `json:"url"`
	Code      int64  `json:"code"`
	Foo       string `json:"foo"`
	BuildTime string `json:"buildTime"`
}

type testSignaturePayload struct {
	Body      testSignatureBody `json:"body"`
	Signature string            `json:"signature"`
}

// expectedSignatureHeader independently re-derives the expected x-mas header using only stdlib, as a black-box oracle that doesn't reach into fotmob's unexported signing internals.
func expectedSignatureHeader(t *testing.T, requestURI string, code int64, foo, buildTime, suffix string) string {
	t.Helper()

	body := testSignatureBody{URL: requestURI, Code: code, Foo: foo, BuildTime: buildTime}

	bodyJSON, err := marshalCompactForTest(body)
	require.NoError(t, err)

	sum := md5.Sum(append(bodyJSON, suffix...))
	signature := strings.ToUpper(hex.EncodeToString(sum[:]))

	payloadJSON, err := marshalCompactForTest(testSignaturePayload{Body: body, Signature: signature})
	require.NoError(t, err)

	return base64.StdEncoding.EncodeToString(payloadJSON)
}

// marshalCompactForTest mirrors JS's JSON.stringify: unlike json.Marshal/json.Encoder, it must not HTML-escape &, <, > to match what fotmob's verifier expects.
func marshalCompactForTest(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}

	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
