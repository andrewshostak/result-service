package fotmobscraping

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/andrewshostak/result-service/config"
	"github.com/andrewshostak/result-service/internal/app/models"
)

var nextDataPattern = regexp.MustCompile(`(?s)<script id="__NEXT_DATA__"[^>]*>(.*?)</script>`)

// maxPageBodySize caps the response size we'll read, well above the ~2.8 MB observed for a real team page.
const maxPageBodySize = 10 << 20 // 10 MiB

type Client struct {
	httpClient HTTPManager
	logger     Logger
	config     config.Fotmob
}

func NewClient(httpClient HTTPManager, logger Logger, config config.Fotmob) *Client {
	return &Client{httpClient: httpClient, logger: logger, config: config}
}

// GetTeamFixtures returns all fixtures (current season, all competitions) for the given FotMob team id, as reported on the team's fixtures page.
func (c *Client) GetTeamFixtures(ctx context.Context, teamID string) ([]models.ProviderAPIMatch, error) {
	path := fmt.Sprintf("/en-GB/teams/%s/fixtures/x", teamID)

	pageProps, err := c.fetchPageProps(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch team fixtures page: %w", err)
	}

	var props TeamPageProps
	if err := json.Unmarshal(pageProps, &props); err != nil {
		return nil, fmt.Errorf("failed to decode team fixtures page props: %w", err)
	}

	fallbackKey := fmt.Sprintf("team-%s", teamID)
	rawTeamData, ok := props.Fallback[fallbackKey]
	if !ok {
		return nil, fmt.Errorf("team fixtures page props don't contain fallback key %s", fallbackKey)
	}

	var data TeamData
	if err := json.Unmarshal(rawTeamData, &data); err != nil {
		return nil, fmt.Errorf("failed to decode team fixtures data: %w", err)
	}

	matches, err := toDomainProviderAPIMatches(data.Fixtures.AllFixtures.Fixtures)
	if err != nil {
		return nil, fmt.Errorf("failed to map team fixtures to matches: %w", err)
	}

	return matches, nil
}

// fetchPageProps GETs a FotMob page and extracts props.pageProps from the embedded __NEXT_DATA__ script.
func (c *Client) fetchPageProps(ctx context.Context, path string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.config.APIBaseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request to get page %s: %w", path, err)
	}

	// CloudFront caches this page for up to an hour; a changing query param busts that cache so match status isn't stale.
	query := req.URL.Query()
	query.Set("_", fmt.Sprintf("%d", time.Now().UnixNano()))
	req.URL.RawQuery = query.Encode()

	req.Header.Set("User-Agent", "golang-app")

	// TODO: temporary, remove once we have enough data on request duration in prod.
	start := time.Now()
	res, err := c.httpClient.Do(req)
	c.logger.Info().Str("path", path).Dur("duration", time.Since(start)).Msg("sent request to get page")
	if err != nil {
		return nil, fmt.Errorf("failed to send request to get page %s: %w", path, err)
	}

	defer func() {
		if err := res.Body.Close(); err != nil {
			c.logger.Error().Err(err).Msg("couldn't close response body")
		}
	}()

	if res.StatusCode != http.StatusOK {
		return nil, errors.New(fmt.Sprintf("failed to get page %s, status code %d", path, res.StatusCode))
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxPageBodySize+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read page %s response body: %w", path, err)
	}

	if len(body) > maxPageBodySize {
		return nil, fmt.Errorf("page %s response body exceeds %d bytes limit", path, maxPageBodySize)
	}

	match := nextDataPattern.FindSubmatch(body)
	if match == nil {
		return nil, fmt.Errorf("__NEXT_DATA__ script not found on page %s, page layout may have changed", path)
	}

	var root nextData
	if err := json.Unmarshal(match[1], &root); err != nil {
		return nil, fmt.Errorf("failed to decode __NEXT_DATA__ on page %s: %w", path, err)
	}

	return root.Props.PageProps, nil
}
