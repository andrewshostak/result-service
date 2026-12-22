package testutils

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/brianvoe/gofakeit/v6"
)

func CompareRequest(t *testing.T, expected, actual *http.Request) bool {
	t.Helper()

	if expected.Method != actual.Method {
		t.Logf("expected request method: %s, got: %s", expected.Method, actual.Method)

		return false
	}

	// fotmobscraping appends a "_" cache-busting query param with a random value on every request; ignore it here.
	actualURL := *actual.URL
	query := actualURL.Query()
	query.Del("_")
	actualURL.RawQuery = query.Encode()

	if expected.URL.String() != actualURL.String() {
		t.Logf("expected URL: %s, got: %s", expected.URL.String(), actualURL.String())

		return false
	}

	if !reflect.DeepEqual(expected.Header, actual.Header) {
		t.Logf("expected headers: %s, got: %s", expected.Header, actual.Header)

		return false
	}

	if expected.ContentLength != actual.ContentLength {
		t.Logf("expected body conent-length: %d, got: %d", expected.ContentLength, actual.ContentLength)

		return false
	}

	return true
}

func RandomFutureDate(t *testing.T) time.Time {
	t.Helper()
	return time.Now().Add(time.Duration(gofakeit.IntRange(0, 10000)) * time.Minute)
}
