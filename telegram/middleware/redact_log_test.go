package middleware

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// closedServerErr returns the *url.Error net/http gives for a refused
// connection to a URL with a key in its path (the shape of a bot-API URL).
func closedServerErr(t *testing.T) error {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	target := srv.URL + "/botKEY-SENTINEL-123/answerCallbackQuery"
	srv.Close()
	resp, err := http.Get(target) //nolint:gosec,noctx // test: target is a closed local server
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("expected a connection error")
	}
	if !strings.Contains(err.Error(), "KEY-SENTINEL-123") {
		t.Fatalf("precondition: transport error must carry the URL, got %q", err)
	}
	return err
}

func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestAutoRespond_FailureWarnOmitsKeyInURL(t *testing.T) {
	buf := captureSlog(t)
	cause := closedServerErr(t)
	h := AutoRespond(func(string) error { return cause })(nopHandler)
	_ = h(context.Background(), mkCbUpd(1, "cb", 2))
	out := buf.String()
	if !strings.Contains(out, "answer callback failed") {
		t.Fatalf("warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}

func TestDeletePrev_FailureWarnOmitsKeyInURL(t *testing.T) {
	buf := captureSlog(t)
	cause := closedServerErr(t)
	h := DeletePrev(func(int64, int) error { return cause })(nopHandler)
	_ = h(context.Background(), mkCbUpd(1, "cb", 2))
	out := buf.String()
	if !strings.Contains(out, "delete failed") {
		t.Fatalf("warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}
