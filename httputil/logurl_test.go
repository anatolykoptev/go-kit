package httputil

import "testing"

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
