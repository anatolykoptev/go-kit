package llm

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// leakyCloseBody fails Close with a *url.Error that repeats the request URL,
// which is how net/http reports a transport failure.
type leakyCloseBody struct {
	io.Reader
	err error
}

func (b leakyCloseBody) Close() error { return b.err }

type leakyCloseRT struct{ closeErr error }

func (rt leakyCloseRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       leakyCloseBody{strings.NewReader(`{"choices":[]}`), rt.closeErr},
	}, nil
}

// TestDoRequest_CloseWarnRedactsErrorURL: the error attr of the body-close
// warning must not repeat the key a *url.Error carries in its URL.
func TestDoRequest_CloseWarnRedactsErrorURL(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const keyURL = "https://api.example.test/KEY-SENTINEL-123/v1"
	closeErr := &url.Error{Op: "Post", URL: keyURL + "/chat/completions", Err: io.ErrUnexpectedEOF}
	c := NewClient("", "", "m", WithHTTPClient(&http.Client{Transport: leakyCloseRT{closeErr}}))
	_, _ = c.doRequest(context.Background(), keyURL, "k", &ChatRequest{})

	out := buf.String()
	if !strings.Contains(out, "response body close failed") {
		t.Fatalf("close warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}
