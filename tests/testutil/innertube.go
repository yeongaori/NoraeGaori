//go:build testhooks

package testutil

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"noraegaori/internal/youtube"
)

type InnertubeTransport func(*http.Request) (*http.Response, error)

func (transport InnertubeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func StubInnertube(t *testing.T, status, reason string) {
	t.Helper()

	body := fmt.Sprintf(`{"playabilityStatus":{"status":%q,"reason":%q}}`, status, reason)
	client := &http.Client{Transport: InnertubeTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})}

	initialized := &sync.Once{}
	initialized.Do(func() {})
	Swap(t, youtube.HookInnertubeOnce, initialized)
	Swap(t, youtube.HookInnertubeClient, youtube.HookCreateInnertubeClient(&youtube.HookInnertubeClientFields{ClientName: "TEST", HTTPClient: client}))
}
