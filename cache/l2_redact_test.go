package cache_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/anatolykoptev/go-kit/cache"
)

// TestNewRedisL2_InvalidURLWarnOmitsSecret: redis.ParseURL's error repeats the
// whole URL, password included.
func TestNewRedisL2_InvalidURLWarnOmitsSecret(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	if r := cache.NewRedisL2("redis://:KEY-SENTINEL-123@host:badport/0", 0, "p"); r != nil {
		t.Fatal("expected nil L2 for an invalid URL")
	}
	out := buf.String()
	if !strings.Contains(out, "invalid redis URL") {
		t.Fatalf("warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the secret: %s", out)
	}
}
