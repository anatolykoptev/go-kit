package html

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/anatolykoptev/go-kit/render"
)

// TestEmbedImages_FailureWarnOmitsKeyInURL: a failed image fetch logs the
// source and the *url.Error, both of which carry the full URL. A key in the
// path or query must reach neither.
func TestEmbedImages_FailureWarnOmitsKeyInURL(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	// Port 1 is refused (and a loopback host is also blocked by the SSRF guard):
	// either way the fetch fails with an error that repeats the URL.
	const src = "http://127.0.0.1:1/KEY-SENTINEL-123/z.png?token=KEY-SENTINEL-123"
	doc, source := parseMarkdownWithImage(t, "![x]("+src+")")
	if err := embedImages(context.Background(), doc, source, render.ImageEmbedOptions{}); err != nil {
		t.Fatalf("embedImages: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "image embed failed") {
		t.Fatalf("failure warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key: %s", out)
	}
}

// TestEmbedImages_RelativeSrcOmitsSecret: a relative image src carrying a key
// must not leak into either the src or error log attributes.
func TestEmbedImages_RelativeSrcOmitsSecret(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const src = "/KEY-SENTINEL-123/z.png?token=KEY-SENTINEL-123"
	doc, source := parseMarkdownWithImage(t, "![x]("+src+")")
	if err := embedImages(context.Background(), doc, source, render.ImageEmbedOptions{}); err != nil {
		t.Fatalf("embedImages: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "image embed failed") {
		t.Fatalf("failure warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the key from relative src: %s", out)
	}
}

// TestRenderCoverPage_DisallowedLogoOmitsSecret: a rejected logo URL must not
// log userinfo, path, or query secrets.
func TestRenderCoverPage_DisallowedLogoOmitsSecret(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	_ = renderCoverPage(&render.CoverPage{
		Title: "Report",
		Logo:  "ftp://user:KEY-SENTINEL-123@files.example.test/KEY-SENTINEL-123/logo.png",
	})
	out := buf.String()
	if !strings.Contains(out, "cover logo URL scheme not allowed") {
		t.Fatalf("warning not logged: %q", out)
	}
	if strings.Contains(out, "KEY-SENTINEL-123") {
		t.Errorf("log output leaks the secret: %s", out)
	}
}
