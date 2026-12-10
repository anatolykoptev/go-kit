package stt

import (
	"net/http"
	"testing"
	"time"
)

// TestTimeoutSurvivesOptionOrder verifies that WithTimeout is not undone by a
// later WithHTTPClient (and vice versa): New applies the stored timeout to the
// HTTP client after all options ran, and never mutates a caller-supplied client.
func TestTimeoutSurvivesOptionOrder(t *testing.T) {
	const want = 7 * time.Second
	cases := []struct {
		name string
		opts func(hc *http.Client) []Option
	}{
		{
			name: "timeout before client",
			opts: func(hc *http.Client) []Option {
				return []Option{WithTimeout(want), WithHTTPClient(hc)}
			},
		},
		{
			name: "client before timeout",
			opts: func(hc *http.Client) []Option {
				return []Option{WithHTTPClient(hc), WithTimeout(want)}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Mutation: drop the applyTimeout call in New (voice/stt/client.go)
			// and this goes RED: the "client before timeout" client keeps
			// timeout 0 and the "timeout before client" one keeps 60s.
			hc := &http.Client{}
			c := New("http://stt.invalid", tc.opts(hc)...)
			if c.http.Timeout != want {
				t.Errorf("http client timeout = %v, want %v", c.http.Timeout, want)
			}
			if hc.Timeout != 0 {
				t.Errorf("caller-supplied http client mutated: timeout = %v", hc.Timeout)
			}
		})
	}
}
