package llm

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
)

type urlAttrCapture struct {
	mu   sync.Mutex
	urls []string
}

func (c *urlAttrCapture) Enabled(context.Context, slog.Level) bool { return true }
func (c *urlAttrCapture) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "url" {
			c.urls = append(c.urls, a.Value.String())
		}
		return true
	})
	return nil
}
func (c *urlAttrCapture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *urlAttrCapture) WithGroup(string) slog.Handler      { return c }

// closeErrBody returns a body whose Close fails, which drives the body-close
// warning in doRequest.
type closeErrBody struct{ io.Reader }

func (closeErrBody) Close() error { return errors.New("close failed") }

type fakeRT struct{}

func (fakeRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       closeErrBody{strings.NewReader(`{"choices":[]}`)},
	}, nil
}

// TestDoRequest_CloseWarnOmitsKeyInURL: the body-close warning must carry only
// scheme://host of the endpoint, never a path or query holding a key.
func TestDoRequest_CloseWarnOmitsKeyInURL(t *testing.T) {
	h := &urlAttrCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(prev) })

	c := NewClient("", "", "m", WithHTTPClient(&http.Client{Transport: fakeRT{}}))
	const keyURL = "https://api.example.test/SECRETKEY123/v1"
	_, _ = c.doRequest(context.Background(), keyURL, "k", &ChatRequest{})

	if len(h.urls) != 1 {
		t.Fatalf("expected one url attr, got %d: %v", len(h.urls), h.urls)
	}
	if h.urls[0] != "https://api.example.test" {
		t.Errorf("logged url = %q, want %q", h.urls[0], "https://api.example.test")
	}
	if strings.Contains(h.urls[0], "SECRETKEY123") {
		t.Errorf("logged url leaks key: %q", h.urls[0])
	}
}
