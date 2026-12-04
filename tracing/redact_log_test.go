package tracing

import (
	"bytes"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
)

// TestLogExporterInitFailure_OmitsKeyInURL: the endpoint may carry a key in its
// path or query, and a URL parse error repeats it.
func TestLogExporterInitFailure_OmitsKeyInURL(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const endpoint = "https://otel.example.test:4318/KEY-SENTINEL-123?token=KEY-SENTINEL-123"
	logExporterInitFailure(endpoint, &url.Error{Op: "parse", URL: endpoint, Err: errors.New("invalid port")})

	out := buf.String()
	if !strings.Contains(out, "OTLP exporter init failed") {
		t.Fatalf("warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}
