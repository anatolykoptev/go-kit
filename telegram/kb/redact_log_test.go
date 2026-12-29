package kb

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDefaultOnError_OmitsKeyInURL: the default handler logs whatever error a
// handler returned, including a bot-API transport error with the token in its URL.
func TestDefaultOnError_OmitsKeyInURL(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	srv := httptest.NewServer(http.NotFoundHandler())
	target := srv.URL + "/botKEY-SENTINEL-123/sendMessage"
	srv.Close()
	resp, err := http.Get(target) //nolint:gosec,noctx // test: target is a closed local server
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("expected a connection error")
	}

	defaultOnError(err)

	out := buf.String()
	if !strings.Contains(out, "[kb] error") {
		t.Fatalf("error not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}
