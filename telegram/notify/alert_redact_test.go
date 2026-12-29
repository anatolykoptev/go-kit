package notify_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/anatolykoptev/go-kit/telegram/notify"
)

func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// TestAlert_DeliveryFailureWarnOmitsKeyInURL drives a real transport failure
// (server closed) against a webhook URL with a key in its path: the *url.Error
// from client.Do repeats the full URL.
func TestAlert_DeliveryFailureWarnOmitsKeyInURL(t *testing.T) {
	buf := captureSlog(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	hook := srv.URL + "/KEY-SENTINEL-123/services"
	srv.Close()

	sink := notify.NewAlertSink(notify.WithWebhookURL(hook))
	if err := sink.Alert(context.Background(), notify.Alert{Name: "x", Severity: notify.Warning}); err != nil {
		t.Fatalf("delivery is best-effort, got %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "alert webhook delivery failed") {
		t.Fatalf("delivery warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}

type leakyCloseBody struct {
	io.Reader
	err error
}

func (b leakyCloseBody) Close() error { return b.err }

type leakyCloseRT struct{ closeErr error }

func (rt leakyCloseRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       leakyCloseBody{strings.NewReader(`{}`), rt.closeErr},
	}, nil
}

func TestAlert_CloseWarnOmitsKeyInErrorURL(t *testing.T) {
	buf := captureSlog(t)
	closeErr := &url.Error{Op: "Post", URL: "https://hooks.example.test/KEY-SENTINEL-123/services", Err: io.ErrUnexpectedEOF}
	sink := notify.NewAlertSink(
		notify.WithWebhookURL("https://hooks.example.test/KEY-SENTINEL-123/services"),
		notify.WithHTTPClient(&http.Client{Transport: leakyCloseRT{closeErr}}),
	)
	_ = sink.Alert(context.Background(), notify.Alert{Name: "x", Severity: notify.Warning})
	out := buf.String()
	if !strings.Contains(out, "response body close failed") {
		t.Fatalf("close warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}
