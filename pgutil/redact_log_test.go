package pgutil

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"
)

type leakyDSNErr struct {
	secret string
}

func (e leakyDSNErr) Error() string {
	return "postgres://user:" + e.secret + "@db.example.test:5432/app"
}
func (e leakyDSNErr) MarshalJSON() ([]byte, error) {
	return []byte(`{"dsn":"postgres://user:` + e.secret + `@db.example.test:5432/app"}`), nil
}
func (e leakyDSNErr) LogValue() slog.Value {
	return slog.StringValue("dsn=postgres://user:" + e.secret + "@db.example.test:5432/app")
}

// TestConnect_OptionalWarnOmitsSecret verifies that pgutil.Connect logs only
// the sanitized origin and allowlisted failure category, never raw error text
// or custom MarshalJSON / LogValuer payloads.
func TestConnect_OptionalWarnOmitsSecret(t *testing.T) {
	const key = "KEY-SENTINEL-123"
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	_, err := Connect(context.Background(), Options{
		MaxAttempts: 2,
		InitDelay:   time.Millisecond,
		MaxDelay:    time.Millisecond,
		Optional:    true,
		Logger:      logger,
		Name:        "postgres",
	}, func(context.Context) (int, error) {
		return 0, fmt.Errorf("connect %w", &url.Error{
			Op:  "dial",
			URL: "postgres://user:" + key + "@db.example.test:5432/app",
			Err: fmt.Errorf("%w: %w", syscall.ECONNREFUSED, leakyDSNErr{secret: key}),
		})
	})
	if err != nil {
		t.Fatalf("optional connect must return nil error, got %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "unavailable, running in degraded mode") {
		t.Fatalf("expected degraded-mode warning, got: %s", out)
	}
	if strings.Contains(out, key) {
		t.Errorf("log output leaks DSN secret: %s", out)
	}
	if !strings.Contains(out, `"origin":"postgres://db.example.test:5432"`) {
		t.Errorf("expected sanitized origin in log: %s", out)
	}
	if !strings.Contains(out, `"error":"connection_refused"`) {
		t.Errorf("expected allowlisted error category in log: %s", out)
	}
}
