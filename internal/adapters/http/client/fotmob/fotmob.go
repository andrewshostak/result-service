package fotmob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/app/models"
)

const matchesPath = "/api/data/matches"

const (
	DateFormat = "20060102"
	Timezone   = "UTC"
)

type FotmobClient struct {
	httpClient        HTTPManager
	logger            Logger
	config            config.Fotmob
	signatureProvider SignatureProvider
}

func NewFotmobClient(httpClient HTTPManager, logger Logger, config config.Fotmob, signatureProvider SignatureProvider) *FotmobClient {
	return &FotmobClient{httpClient: httpClient, logger: logger, config: config, signatureProvider: signatureProvider}
}

func (c *FotmobClient) Name() string {
	return "fotmob"
}

func (c *FotmobClient) GetTeams(ctx context.Context, date time.Time) ([]models.ProviderAPITeam, error) {
	response, err := c.fetchMatchesByDate(ctx, date)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch matches by date: %w", err)
	}

	return toDomainProviderAPITeams(*response), nil
}

func (c *FotmobClient) GetMatches(ctx context.Context, date time.Time) ([]models.ProviderAPIMatch, error) {
	response, err := c.fetchMatchesByDate(ctx, date)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch matches by date: %w", err)
	}

	matches, err := toDomainProviderAPIMatches(*response)
	if err != nil {
		return nil, fmt.Errorf("failed to map fotmob response to matches: %w", err)
	}

	return matches, nil
}

func (c *FotmobClient) fetchMatchesByDate(ctx context.Context, date time.Time) (*MatchesResponse, error) {
	url := c.config.APIBaseURL + matchesPath

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request to get matches by date: %w", err)
	}

	q := req.URL.Query()
	q.Add("date", date.Format(DateFormat))
	q.Add("timezone", Timezone)
	req.URL.RawQuery = q.Encode()

	req.Header.Set("User-Agent", "golang-app")

	res, err := c.doMatchesRequestWithSignatureRetry(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request to get matches by date: %w", err)
	}

	defer func() {
		err := res.Body.Close()
		if err != nil {
			c.logger.Error().Err(err).Msg("couldn't close response body")
		}
	}()

	if res.StatusCode == http.StatusOK {
		var body MatchesResponse
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			return nil, fmt.Errorf("failed to decode get matches by date response body: %w", err)
		}

		return &body, nil
	}

	return nil, errors.New(fmt.Sprintf("failed to get matches by date, status code %d", res.StatusCode))
}

// doMatchesRequestWithSignatureRetry does at most two attempts: a 401 usually means fotmob rotated its build, so it invalidates the cached signature ingredients and resends the request once.
func (c *FotmobClient) doMatchesRequestWithSignatureRetry(ctx context.Context, req *http.Request) (*http.Response, error) {
	res, err := c.doMatchesRequest(ctx, req)
	if err != nil {
		return nil, err
	}

	if res.StatusCode == http.StatusUnauthorized {
		if err := res.Body.Close(); err != nil {
			c.logger.Error().Err(err).Msg("couldn't close response body")
		}
		c.signatureProvider.Invalidate()

		return c.doMatchesRequest(ctx, req)
	}

	return res, nil
}

// doMatchesRequest sets a fresh signature header (cached ingredients, recomputed signature) and sends the request. The request has a nil body (GET), so it's safe to resend as-is.
func (c *FotmobClient) doMatchesRequest(ctx context.Context, req *http.Request) (*http.Response, error) {
	header, err := c.signatureProvider.Header(ctx, req.URL.RequestURI())
	if err != nil {
		return nil, err
	}
	req.Header.Set(signatureHeaderName, header)

	return c.httpClient.Do(req)
}
