package rerank

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

// failRT fails the round trip with an error that repeats a URL holding a key,
// the way a proxying transport reports a failure.
type failRT struct{}

func (failRT) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New(`proxy dial "https://api.example.test/KEY-SENTINEL-123/v1/rerank" refused`)
}

func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func leakyCloseClient() *http.Client {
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

// TestClient_RerankFailureRedactsKeyInURL drives a real transport failure
// (server closed) against a base URL with a key in its path.
func TestClient_RerankFailureRedactsKeyInURL(t *testing.T) {
	buf := captureSlog(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL + "/KEY-SENTINEL-123"
	srv.Close()

	c := NewClient(base, WithRetry(NoRetry))
	c.logger = slog.Default()
	res, err := c.RerankWithResult(context.Background(), "q", []Doc{{ID: "a", Text: "a"}})
	if err == nil || res == nil || res.Err == nil {
		t.Fatalf("expected a degraded result with the transport error, got %+v / %v", res, err)
	}
	assertNoKey(t, buf, "rerank failed")
}

func TestClient_CohereCloseWarnRedactsErrorURL(t *testing.T) {
	buf := captureSlog(t)
	c := NewClient("https://api.example.test/KEY-SENTINEL-123", WithRetry(NoRetry), WithHTTPClient(leakyCloseClient()))
	_, _ = c.callCohere(context.Background(), "q", []string{"a"})
	assertNoKey(t, buf, "response body close failed")
}

func TestJina_FailureAndCloseWarnRedactErrorURL(t *testing.T) {
	buf := captureSlog(t)
	j := NewJinaRerankClient("k", "m", slog.Default())
	j.httpClient = &http.Client{Transport: failRT{}}
	_, _ = j.RerankWithResult(context.Background(), "q", []Doc{{ID: "a", Text: "a"}})
	assertNoKey(t, buf, "jina rerank failed")

	buf2 := captureSlog(t)
	j.httpClient = leakyCloseClient()
	_, _ = j.doRequest(context.Background(), []byte(`{}`))
	assertNoKey(t, buf2, "response body close failed")
}

func TestVoyage_FailureAndCloseWarnRedactErrorURL(t *testing.T) {
	buf := captureSlog(t)
	v := NewVoyageRerankClient("k", "m", slog.Default())
	v.httpClient = &http.Client{Transport: failRT{}}
	_, _ = v.RerankWithResult(context.Background(), "q", []Doc{{ID: "a", Text: "a"}})
	assertNoKey(t, buf, "voyage rerank failed")

	buf2 := captureSlog(t)
	v.httpClient = leakyCloseClient()
	_, _ = v.doRequest(context.Background(), []byte(`{}`))
	assertNoKey(t, buf2, "response body close failed")
}
