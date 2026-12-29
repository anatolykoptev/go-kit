package embed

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
		Body:       leakyCloseBody{strings.NewReader(`{}`), rt.closeErr},
	}, nil
}

// captureSlog sends the default logger into a buffer for the test.
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func leakyClient(t *testing.T) *http.Client {
	t.Helper()
	closeErr := &url.Error{Op: "Post", URL: "https://api.example.test/KEY-SENTINEL-123/v1", Err: io.ErrUnexpectedEOF}
	return &http.Client{Transport: leakyCloseRT{closeErr}}
}

func assertNoKey(t *testing.T, buf *bytes.Buffer, wantMsg string) {
	t.Helper()
	out := buf.String()
	if !strings.Contains(out, wantMsg) {
		t.Fatalf("expected log %q, got %q", wantMsg, out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}

func TestHTTPEmbedder_CloseWarnRedactsErrorURL(t *testing.T) {
	buf := captureSlog(t)
	h := NewHTTPEmbedder("https://api.example.test/KEY-SENTINEL-123", "m", 4, slog.Default())
	h.client = leakyClient(t)
	_, _ = h.Embed(context.Background(), []string{"x"})
	assertNoKey(t, buf, "response body close failed")
}

func TestOllamaClient_CloseWarnRedactsErrorURL(t *testing.T) {
	buf := captureSlog(t)
	c := NewOllamaClient("https://api.example.test/KEY-SENTINEL-123", "m", slog.Default())
	c.httpClient = leakyClient(t)
	_, _ = c.Embed(context.Background(), []string{"x"})
	assertNoKey(t, buf, "response body close failed")
}

func TestVoyageClient_CloseWarnRedactsErrorURL(t *testing.T) {
	buf := captureSlog(t)
	v := NewVoyageClient("k", "m", slog.Default())
	v.httpClient = leakyClient(t)
	_, _, _ = v.doRequest(context.Background(), []byte(`{}`), []string{"x"})
	assertNoKey(t, buf, "response body close failed")
}
