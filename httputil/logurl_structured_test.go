package httputil

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Round-2 review: a valid URL may hold an apostrophe, and a *url.Error may
// carry a relative URL; neither can be delimited by the text scrub alone.
func TestRedactErr_StructuredURLField(t *testing.T) {
	const key = "KEY-SENTINEL-123"
	cases := map[string]string{
		"apostrophe before key": "https://api.example.test/v1/search?label=it's&api_key=" + key,
		"apostrophe in path":    "https://api.example.test/it's/" + key + "/x",
		"relative url":          "/v1/" + key + "/%zz",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			ue := &url.Error{Op: "Get", URL: raw, Err: errors.New("dial tcp 10.0.0.1:443: connect: connection refused")}
			for _, err := range []error{ue, fmt.Errorf("fetch: %w", ue)} {
				got := RedactErr(err)
				if strings.Contains(got.Error(), key) {
					t.Fatalf("leaks the key: %q", got)
				}
				if !errors.Is(got, ue) {
					t.Fatal("errors.Is must still reach the original")
				}
				if again := RedactErr(got); again != got { //nolint:errorlint // identity, not chain, is the contract
					t.Fatal("second pass must return the same value")
				}
			}
		})
	}
}

// A real transport failure: net/http builds the *url.Error itself.
func TestRedactErr_RealTransportFailureWithApostrophe(t *testing.T) {
	const key = "KEY-SENTINEL-123"
	srv := httptest.NewServer(http.NotFoundHandler())
	target := srv.URL + "/search?label=it's&api_key=" + key
	srv.Close()
	req, rerr := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
	if rerr != nil {
		t.Fatal(rerr)
	}
	resp, err := http.DefaultClient.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected a dial failure")
	}
	if got := RedactErr(err).Error(); strings.Contains(got, key) {
		t.Fatalf("leaks the key: %q", got)
	}
}

func TestForLog_IPv6ZoneIsIdempotent(t *testing.T) {
	first := ForLog("http://[fe80::1%25en0]/path?k=KEY-SENTINEL-123")
	if first == "<unparseable>" || strings.Contains(first, "KEY-SENTINEL") {
		t.Fatalf("first pass = %q", first)
	}
	if second := ForLog(first); second != first {
		t.Fatalf("not idempotent: %q then %q", first, second)
	}
}
