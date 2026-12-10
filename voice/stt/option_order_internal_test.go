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

// TestWithTimeoutScope covers the edges of the stored timeout: an explicit
// zero reaches the HTTP client (no client deadline, as http.Client reads it),
// an omitted WithTimeout leaves the client's own timeout alone, and With scopes
// a timeout to its own option batch.
func TestWithTimeoutScope(t *testing.T) {
	t.Run("explicit zero is applied", func(t *testing.T) {
		// Mutation: restore `c.timeout <= 0` as the guard in applyTimeout
		// (voice/stt/client.go) and this goes RED: the 60s default stays.
		c := New("http://stt.invalid", WithTimeout(0))
		if c.http.Timeout != 0 {
			t.Errorf("WithTimeout(0): http timeout = %v, want 0", c.http.Timeout)
		}
	})
	t.Run("omitted keeps the client timeout", func(t *testing.T) {
		hc := &http.Client{Timeout: 3 * time.Second}
		c := New("http://stt.invalid", WithHTTPClient(hc))
		if c.http.Timeout != 3*time.Second {
			t.Errorf("no WithTimeout: http timeout = %v, want 3s", c.http.Timeout)
		}
		if def := New("http://stt.invalid"); def.http.Timeout != defaultTimeout {
			t.Errorf("default timeout = %v, want %v", def.http.Timeout, defaultTimeout)
		}
	})
	t.Run("With applies its own timeout", func(t *testing.T) {
		// Mutation: delete cp.applyTimeout() in With (voice/stt/client.go) and
		// this goes RED: the copy keeps the parent's 60s.
		parent := New("http://stt.invalid")
		cp := parent.With(WithTimeout(9 * time.Second))
		if cp.http.Timeout != 9*time.Second {
			t.Errorf("With(WithTimeout): http timeout = %v, want 9s", cp.http.Timeout)
		}
		if parent.http.Timeout != defaultTimeout {
			t.Errorf("parent mutated: http timeout = %v", parent.http.Timeout)
		}
	})
	t.Run("With: earlier timeout does not override a replacement client", func(t *testing.T) {
		// Mutation: drop `cp.timeoutSet = false` in With and this goes RED: the
		// parent's 5s overwrites the supplied client's 40s.
		hc := &http.Client{Timeout: 40 * time.Second}
		cp := New("http://stt.invalid", WithTimeout(5*time.Second)).With(WithHTTPClient(hc))
		if cp.http.Timeout != 40*time.Second {
			t.Errorf("With(WithHTTPClient): http timeout = %v, want the supplied 40s", cp.http.Timeout)
		}
		if hc.Timeout != 40*time.Second {
			t.Errorf("caller-supplied client mutated: %v", hc.Timeout)
		}
	})
	t.Run("With: client then timeout in one batch", func(t *testing.T) {
		hc := &http.Client{}
		cp := New("http://stt.invalid").With(WithHTTPClient(hc), WithTimeout(6*time.Second))
		if cp.http.Timeout != 6*time.Second {
			t.Errorf("http timeout = %v, want 6s", cp.http.Timeout)
		}
	})
}
