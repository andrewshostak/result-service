package fotmob

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/andrewshostak/result-service/config"
)

const (
	jsScriptPathPrefix     = "/_next/static/chunks/pages/_app-"
	ingredientSearchWindow = 4000 // bytes scanned forward from the first signatureMarker occurrence; real offsets observed are well under 200 bytes

	signatureMarker     = "x-mas" // literal marker fotmob's bundle uses to locate the signing code; update if fotmob renames it
	signatureHeaderName = "x-mas" // the HTTP header fotmob expects the signature in; update if fotmob renames it
)

var (
	scriptSrcPattern = regexp.MustCompile(`src="([^"]*` + regexp.QuoteMeta(jsScriptPathPrefix) + `[a-z0-9]+\.js)"`)
	fooPattern       = regexp.MustCompile(`foo:"(production:[0-9a-f]+)"`)
	buildTimePattern = regexp.MustCompile(`buildTime:"(\d+)"`)
	suffixPattern    = regexp.MustCompile("\\$\\{JSON\\.stringify\\([a-zA-Z0-9_$]+\\)\\}([0-9a-f]{64})`")
)

type signatureIngredients struct {
	buildTime string
	foo       string
	suffix    string
}

type signatureBody struct {
	URL       string `json:"url"`
	Code      int64  `json:"code"`
	Foo       string `json:"foo"`
	BuildTime string `json:"buildTime"`
}

type signaturePayload struct {
	Body      signatureBody `json:"body"`
	Signature string        `json:"signature"`
}

type signatureProvider struct {
	httpClient HTTPManager
	logger     Logger
	config     config.Fotmob

	mu sync.Mutex
	// nil until first loaded (or after Invalidate); always replaced as a whole, never mutated in place, so reads outside the lock stay safe.
	ingredients *signatureIngredients
}

func NewSignatureProvider(httpClient HTTPManager, logger Logger, config config.Fotmob) *signatureProvider {
	return &signatureProvider{httpClient: httpClient, logger: logger, config: config}
}

func (p *signatureProvider) Header(ctx context.Context, requestURI string) (string, error) {
	ingredients, err := p.loadIngredients(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to get signature ingredients: %w", err)
	}

	header, err := buildSignatureHeader(requestURI, time.Now().UnixMilli(), ingredients)
	if err != nil {
		return "", fmt.Errorf("failed to build signature header: %w", err)
	}

	return header, nil
}

func (p *signatureProvider) Invalidate() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.ingredients = nil
}

func (p *signatureProvider) loadIngredients(ctx context.Context) (*signatureIngredients, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.ingredients != nil {
		return p.ingredients, nil
	}

	ingredients, err := p.fetchIngredients(ctx)
	if err != nil {
		return nil, err
	}

	p.ingredients = ingredients

	return p.ingredients, nil
}

func (p *signatureProvider) fetchIngredients(ctx context.Context) (*signatureIngredients, error) {
	start := time.Now()

	html, err := p.get(ctx, p.config.APIBaseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch fotmob homepage: %w", err)
	}

	scriptURL, err := findScriptURL(html)
	if err != nil {
		return nil, err
	}

	js, err := p.get(ctx, scriptURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch fotmob app script: %w", err)
	}

	ingredients, err := extractIngredients(js)
	if err != nil {
		return nil, err
	}

	// TODO: temporary diagnostic log, remove once we know how long the homepage+script fetch typically takes.
	p.logger.Info().Dur("duration", time.Since(start)).Msg("fetched signature ingredients")

	return ingredients, nil
}

func (p *signatureProvider) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "golang-app")

	res, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer func() {
		if cerr := res.Body.Close(); cerr != nil {
			p.logger.Error().Err(cerr).Msg("couldn't close response body")
		}
	}()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code %d", res.StatusCode)
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	return body, nil
}

func buildSignatureHeader(requestURI string, code int64, ingredients *signatureIngredients) (string, error) {
	body := signatureBody{URL: requestURI, Code: code, Foo: ingredients.foo, BuildTime: ingredients.buildTime}

	bodyJSON, err := marshalCompact(body)
	if err != nil {
		return "", fmt.Errorf("failed to marshal signature body: %w", err)
	}

	sum := md5.Sum(append(bodyJSON, ingredients.suffix...))
	signature := strings.ToUpper(hex.EncodeToString(sum[:]))

	payload, err := marshalCompact(signaturePayload{Body: body, Signature: signature})
	if err != nil {
		return "", fmt.Errorf("failed to marshal signature payload: %w", err)
	}

	return base64.StdEncoding.EncodeToString(payload), nil
}

func findScriptURL(html []byte) (string, error) {
	match := scriptSrcPattern.FindSubmatch(html)
	if match == nil {
		return "", errors.New("fotmob app script tag not found in homepage html")
	}

	return string(match[1]), nil
}

func extractIngredients(js []byte) (*signatureIngredients, error) {
	markerIdx := bytes.Index(js, []byte(signatureMarker))
	if markerIdx == -1 {
		return nil, errors.New("signature marker not found in fotmob app script")
	}

	end := markerIdx + ingredientSearchWindow
	if end > len(js) {
		end = len(js)
	}
	window := js[markerIdx:end]

	buildTimeMatch := buildTimePattern.FindSubmatch(window)
	if buildTimeMatch == nil {
		return nil, errors.New("buildTime not found near signature marker in fotmob app script")
	}

	fooMatch := fooPattern.FindSubmatch(window)
	if fooMatch == nil {
		return nil, errors.New("foo not found near signature marker in fotmob app script")
	}

	suffixMatch := suffixPattern.FindSubmatch(window)
	if suffixMatch == nil {
		return nil, errors.New("suffix not found near signature marker in fotmob app script")
	}

	return &signatureIngredients{
		buildTime: string(buildTimeMatch[1]),
		foo:       string(fooMatch[1]),
		suffix:    string(suffixMatch[1]),
	}, nil
}

// marshalCompact mirrors JS's JSON.stringify: unlike json.Marshal/json.Encoder, it must not HTML-escape &, <, > or the signature would desync from what fotmob's verifier expects.
func marshalCompact(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}

	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
