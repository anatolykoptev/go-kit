package httputil

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"
)

// Expected values are literal: a key in the path or query, or userinfo, must
// never reach a log line.
func TestForLog(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"key in path", "https://hooks.example.test/SECRETKEY123/services", "https://hooks.example.test"},
		{"key in query", "https://api.example.com/v1/rerank?api_key=SECRETKEY123", "https://api.example.com"},
		{"userinfo", "https://user:SECRETKEY123@api.example.com:8443/x", "https://api.example.com:8443"},
		{"plain host", "http://example.org", "http://example.org"},
		{"bad URL", "http://[::1", "<unparseable>"},
		{"no host", "/relative/SECRETKEY123", "<unparseable>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ForLog(tc.raw); got != tc.want {
				t.Fatalf("ForLog(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// keyURL carries a fake key in the path; keyQueryURL carries one in the query.
const (
	keyURL      = "https://api.example.test/KEY-SENTINEL-123/v1/rerank"
	keyQueryURL = "https://api.example.test/v1/rerank?api_key=KEY-SENTINEL-123"
)

func TestRedactErr_URLError(t *testing.T) {
	for _, raw := range []string{keyURL, keyQueryURL} {
		raw := raw
		t.Run(raw, func(t *testing.T) {
			err := &url.Error{Op: "Post", URL: raw, Err: errors.New("dial tcp 127.0.0.1:1: connect: connection refused")}
			if !strings.Contains(err.Error(), "KEY-SENTINEL-123") {
				t.Fatalf("precondition: url.Error text must hold the key, got %q", err.Error())
			}
			got := RedactErr(err)
			want := `Post "https://api.example.test": dial tcp 127.0.0.1:1: connect: connection refused`
			if got.Error() != want {
				t.Fatalf("RedactErr text = %q, want %q", got.Error(), want)
			}
		})
	}
}

func TestRedactErr_Wrapped(t *testing.T) {
	inner := &url.Error{Op: "Get", URL: keyURL, Err: io.ErrUnexpectedEOF}
	err := fmt.Errorf("embed: http request to %s: %w", keyURL, inner)

	got := RedactErr(err)
	if strings.Contains(got.Error(), "KEY-SENTINEL-123") {
		t.Fatalf("wrapped error leaks the key: %q", got.Error())
	}
	// errors.Is / errors.As reach the original, which keeps its full text.
	if !errors.Is(got, io.ErrUnexpectedEOF) {
		t.Error("errors.Is no longer finds the root cause")
	}
	var ue *url.Error
	if !errors.As(got, &ue) {
		t.Fatal("errors.As no longer finds *url.Error")
	}
	if ue != inner {
		t.Error("errors.As must return the original *url.Error")
	}
	if !errors.Is(got, err) || errors.Unwrap(got) != err { //nolint:errorlint // identity is the point
		t.Error("Unwrap must return the original error")
	}
}

func TestRedactErr_JSONEscapedAndIPv6(t *testing.T) {
	// A URL inside a JSON-escaped message and an IPv6 host with a path.
	for _, msg := range []string{
		`body {\"url\":\"https://api.example.test/KEY-SENTINEL-123/x\"}`,
		`Get "http://[::1]:8080/KEY-SENTINEL-123/x": refused`,
		`see (https://api.example.test/KEY-SENTINEL-123/x) for details`,
	} {
		got := RedactErr(errors.New(msg)).Error()
		if strings.Contains(got, "KEY-SENTINEL-123") {
			t.Errorf("RedactErr(%q) = %q leaks the key", msg, got)
		}
	}
}

func TestRedactErr_NilAndNoURL(t *testing.T) {
	if got := RedactErr(nil); got != nil {
		t.Fatalf("RedactErr(nil) = %v, want nil", got)
	}
	plain := errors.New("connection reset by peer")
	if got := RedactErr(plain); got != plain { //nolint:errorlint // identity is the point
		t.Fatalf("an error without a URL must come back as the same value, got %v", got)
	}
}

func TestRedactErr_Idempotent(t *testing.T) {
	err := &url.Error{Op: "Post", URL: keyURL, Err: io.EOF}
	once := RedactErr(err)
	twice := RedactErr(once)
	if twice != once { //nolint:errorlint // identity is the point
		t.Fatalf("second RedactErr must return the same value: %v vs %v", twice, once)
	}
}

func TestRedactText(t *testing.T) {
	cases := []struct{ in, want string }{
		{"![x](" + keyURL + ")", "![x](https://api.example.test"},
		{"relative/path/KEY-SENTINEL-123.png", "relative/path/KEY-SENTINEL-123.png"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := RedactText(tc.in); got != tc.want {
			t.Errorf("RedactText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
