package fotmob

import (
	"context"
	"net/http"

	"github.com/rs/zerolog"
)

type Logger interface {
	Error() *zerolog.Event
	Info() *zerolog.Event
}

type HTTPManager interface {
	Do(req *http.Request) (*http.Response, error)
}

type SignatureProvider interface {
	Header(ctx context.Context, requestURI string) (string, error)
	Invalidate()
}
