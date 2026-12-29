package httputil

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
)

// spyErr implements error, json.Marshaler, and slog.LogValuer. Counting calls
// proves ErrAttr / OriginAttr never invoke Error(), MarshalJSON(), or
// LogValue(), so secrets hidden in custom marshalers cannot leak under either
// TextHandler or JSONHandler.
type spyErr struct {
	secret           string
	errorCalls       int
	marshalJSONCalls int
	logValueCalls    int
}

func (e *spyErr) Error() string {
	e.errorCalls++
	return "plain error " + e.secret
}

func (e *spyErr) MarshalJSON() ([]byte, error) {
	e.marshalJSONCalls++
	return []byte(`{"leaked":"` + e.secret + `"}`), nil
}

func (e *spyErr) LogValue() slog.Value {
	e.logValueCalls++
	return slog.StringValue("leaked=" + e.secret)
}

type fakeTimeoutErr struct{}

func (fakeTimeoutErr) Error() string   { return "secret-timeout-KEY-SENTINEL" }
func (fakeTimeoutErr) Timeout() bool   { return true }
func (fakeTimeoutErr) Temporary() bool { return true }

type cyclicErr struct {
	next error
}

func (e *cyclicErr) Error() string { return "cycle" }
func (e *cyclicErr) Unwrap() error { return e.next }

func TestErrCategory(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"ssrf blocked wrapped in url.Error", &url.Error{Op: "Get", URL: keyURL, Err: fmt.Errorf("dial: %w", ErrSSRFBlocked)}, ErrCatSSRFBlocked},
		{"context canceled", &url.Error{Op: "Get", URL: keyURL, Err: context.Canceled}, ErrCatCanceled},
		{"context deadline exceeded", &url.Error{Op: "Get", URL: keyURL, Err: context.DeadlineExceeded}, ErrCatTimeout},
		{"os deadline exceeded", os.ErrDeadlineExceeded, ErrCatTimeout},
		{"http handler timeout", http.ErrHandlerTimeout, ErrCatTimeout},
		{"tls record header", tls.RecordHeaderError{Msg: "KEY-SENTINEL"}, ErrCatTLS},
		{"tls cert verification", &tls.CertificateVerificationError{Err: errors.New("KEY-SENTINEL")}, ErrCatTLS},
		{"tls alert", tls.AlertError(42), ErrCatTLS},
		{"x509 unknown authority", x509.UnknownAuthorityError{}, ErrCatTLS},
		{"x509 hostname", x509.HostnameError{Host: "api.example.test"}, ErrCatTLS},
		{"x509 cert invalid", x509.CertificateInvalidError{}, ErrCatTLS},
		{"dns error", &net.DNSError{Name: "api.example.test", IsNotFound: true}, ErrCatDNS},
		{"dns timeout", &net.DNSError{Name: "api.example.test", IsTimeout: true}, ErrCatTimeout},
		{"connection refused", &url.Error{Op: "Post", URL: keyURL, Err: &net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}}, ErrCatConnectionRefused},
		{"connection reset", fmt.Errorf("read: %w", syscall.ECONNRESET), ErrCatConnectionReset},
		{"broken pipe", fmt.Errorf("write: %w", syscall.EPIPE), ErrCatConnectionReset},
		{"host unreachable", fmt.Errorf("dial: %w", syscall.EHOSTUNREACH), ErrCatUnreachable},
		{"etimedout", fmt.Errorf("dial: %w", syscall.ETIMEDOUT), ErrCatTimeout},
		{"net.Error timeout", fakeTimeoutErr{}, ErrCatTimeout},
		{"net.ErrClosed", net.ErrClosed, ErrCatClosed},
		{"net.OpError generic", &net.OpError{Op: "read", Err: errors.New("KEY-SENTINEL")}, ErrCatNetwork},
		{"net.AddrError", &net.AddrError{Err: "missing port", Addr: "KEY-SENTINEL"}, ErrCatNetwork},
		{"io.EOF", &url.Error{Op: "Post", URL: keyURL, Err: io.EOF}, ErrCatEOF},
		{"io.ErrUnexpectedEOF", &url.Error{Op: "Post", URL: keyURL, Err: io.ErrUnexpectedEOF}, ErrCatEOF},
		{"io.ErrClosedPipe", io.ErrClosedPipe, ErrCatClosed},
		{"os.ErrPermission", os.ErrPermission, ErrCatPermission},
		{"os.ErrNotExist", os.ErrNotExist, ErrCatNotFound},
		{"json syntax error", &json.SyntaxError{Offset: 1}, ErrCatJSON},
		{"json unmarshal type error", &json.UnmarshalTypeError{Value: "string"}, ErrCatJSON},
		{"http.ErrUseLastResponse", &url.Error{Op: "Get", URL: keyURL, Err: http.ErrUseLastResponse}, ErrCatRedirect},
		{"http.ErrHeaderTooLong", http.ErrHeaderTooLong, ErrCatProtocol},
		{"url.EscapeError", url.EscapeError("%zz"), ErrCatInvalidURL},
		{"url.InvalidHostError", url.InvalidHostError("bad"), ErrCatInvalidURL},
		{"url parse error", &url.Error{Op: "parse", URL: keyURL, Err: errors.New("invalid port")}, ErrCatInvalidURL},
		{"nested url parse error", &url.Error{Op: "Get", URL: keyURL, Err: fmt.Errorf("bad redirect: %w", &url.Error{Op: "parse", URL: "/KEY/%zz", Err: errors.New("bad")})}, ErrCatInvalidURL},
		{"generic url.Error", &url.Error{Op: "Get", URL: keyURL, Err: errors.New("custom upstream failure KEY-SENTINEL")}, ErrCatRequest},
		{"plain text with relative URL", fmt.Errorf("svcauth: invalid base URL %q", "/v1/KEY-SENTINEL"), ErrCatUnknown},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ErrCategory(tc.err); got != tc.want {
				t.Fatalf("ErrCategory() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestErrOrigin(t *testing.T) {
	const key = "KEY-SENTINEL-322"

	t.Run("nil and plain", func(t *testing.T) {
		if got := ErrOrigin(nil); got != "" {
			t.Fatalf("ErrOrigin(nil) = %q, want empty", got)
		}
		if got := ErrOrigin(errors.New("plain " + key)); got != "" {
			t.Fatalf("ErrOrigin(plain) = %q, want empty", got)
		}
	})

	t.Run("single url.Error", func(t *testing.T) {
		err := fmt.Errorf("call: %w", &url.Error{Op: "Post", URL: "https://api.example.test/" + key + "?k=" + key, Err: io.EOF})
		if got := ErrOrigin(err); got != "https://api.example.test" {
			t.Fatalf("ErrOrigin = %q, want https://api.example.test", got)
		}
	})

	t.Run("relative url.Error becomes unparseable", func(t *testing.T) {
		err := &url.Error{Op: "Get", URL: "/relative/" + key, Err: io.EOF}
		if got := ErrOrigin(err); got != unparseable {
			t.Fatalf("ErrOrigin = %q, want %q", got, unparseable)
		}
	})

	t.Run("errors.Join prefers parsed origin over unparseable sibling", func(t *testing.T) {
		e1 := &url.Error{Op: "Get", URL: "/rel/" + key, Err: io.EOF}
		e2 := &url.Error{Op: "Get", URL: "https://b.example.test/" + key, Err: io.ErrUnexpectedEOF}
		joined := errors.Join(e1, e2)
		if got := ErrOrigin(joined); got != "https://b.example.test" {
			t.Fatalf("ErrOrigin(joined) = %q, want https://b.example.test", got)
		}
	})

	t.Run("cyclic unwrap terminates safely in ErrOrigin", func(t *testing.T) {
		a := &cyclicErr{}
		b := &cyclicErr{next: a}
		a.next = b
		if got := ErrOrigin(a); got != "" {
			t.Fatalf("ErrOrigin(cycle) = %q, want empty", got)
		}
	})
}

// TestIssue322_AllowlistedHelperEliminatesResiduals verifies every residual
// deferred from PR #321 against both TextHandler and JSONHandler:
//   - hostile redirect Location with relative path or escaped backslash
//   - errors.Join sibling *url.Error branches
//   - custom json.Marshaler + slog.LogValuer error types
//   - plain-text errors quoting a relative URL (e.g. svcauth)
func TestIssue322_AllowlistedHelperEliminatesResiduals(t *testing.T) {
	const key = "KEY-SENTINEL-322"

	logBoth := func(t *testing.T, err error) (textOut, jsonOut string) {
		t.Helper()
		var tb, jb bytes.Buffer
		slog.New(slog.NewTextHandler(&tb, nil)).Warn("op failed", OriginAttr(err), ErrAttr(err))
		slog.New(slog.NewJSONHandler(&jb, nil)).Warn("op failed", OriginAttr(err), ErrAttr(err))
		return tb.String(), jb.String()
	}

	t.Run("malformed redirect location with backslash and relative path", func(t *testing.T) {
		for _, loc := range []string{
			"https://evil.example.test/\\" + key + "/%zz",
			"/rel/" + key + "/%zz",
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", loc)
				w.WriteHeader(http.StatusFound)
			}))
			req, rerr := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/"+key, nil)
			if rerr != nil {
				srv.Close()
				t.Fatal(rerr)
			}
			resp, err := http.DefaultClient.Do(req)
			if resp != nil {
				_ = resp.Body.Close()
			}
			wantOrigin := srv.URL
			srv.Close()
			if err == nil {
				t.Fatalf("expected redirect parse error for Location %q", loc)
			}

			textOut, jsonOut := logBoth(t, err)
			for kind, out := range map[string]string{"text": textOut, "json": jsonOut} {
				if strings.Contains(out, key) {
					t.Errorf("%s log leaked key for Location %q: %s", kind, loc, out)
				}
				if !strings.Contains(out, wantOrigin) {
					t.Errorf("%s log missing origin %q: %s", kind, wantOrigin, out)
				}
				if !strings.Contains(out, ErrCatRequest) {
					t.Errorf("%s log missing category %q: %s", kind, ErrCatRequest, out)
				}
			}
		}
	})

	t.Run("errors.Join siblings", func(t *testing.T) {
		e1 := &url.Error{Op: "Get", URL: "https://a.example.test/" + key, Err: io.EOF}
		e2 := &url.Error{Op: "Get", URL: "/rel/" + key, Err: io.ErrUnexpectedEOF}
		joined := errors.Join(e1, e2)

		textOut, jsonOut := logBoth(t, joined)
		for kind, out := range map[string]string{"text": textOut, "json": jsonOut} {
			if strings.Contains(out, key) {
				t.Errorf("%s log leaked key from joined error: %s", kind, out)
			}
			if !strings.Contains(out, "https://a.example.test") {
				t.Errorf("%s log missing origin: %s", kind, out)
			}
			if !strings.Contains(out, ErrCatEOF) {
				t.Errorf("%s log missing category %q: %s", kind, ErrCatEOF, out)
			}
		}
	})

	t.Run("custom MarshalJSON and slog.LogValuer are never called", func(t *testing.T) {
		se := &spyErr{secret: key}
		textOut, jsonOut := logBoth(t, se)

		for kind, out := range map[string]string{"text": textOut, "json": jsonOut} {
			if strings.Contains(out, key) {
				t.Errorf("%s log leaked key from custom marshaler/valuer: %s", kind, out)
			}
			if !strings.Contains(out, ErrCatUnknown) {
				t.Errorf("%s log missing category %q: %s", kind, ErrCatUnknown, out)
			}
		}
		if se.errorCalls != 0 || se.marshalJSONCalls != 0 || se.logValueCalls != 0 {
			t.Errorf("spy methods invoked: Error=%d MarshalJSON=%d LogValue=%d; want all 0",
				se.errorCalls, se.marshalJSONCalls, se.logValueCalls)
		}
	})

	t.Run("plain text error quoting relative URL", func(t *testing.T) {
		err := fmt.Errorf("svcauth: invalid base URL %q", "/v1/"+key)
		textOut, jsonOut := logBoth(t, err)
		for kind, out := range map[string]string{"text": textOut, "json": jsonOut} {
			if strings.Contains(out, key) {
				t.Errorf("%s log leaked key: %s", kind, out)
			}
			if !strings.Contains(out, ErrCatUnknown) {
				t.Errorf("%s log missing category %q: %s", kind, ErrCatUnknown, out)
			}
		}
	})
}

func TestErrAttrAndOriginAttr_NilAndKindString(t *testing.T) {
	if a := ErrAttr(nil); !a.Equal(slog.Attr{}) {
		t.Fatalf("ErrAttr(nil) = %v, want zero Attr", a)
	}
	if a := OriginAttr(nil); !a.Equal(slog.Attr{}) {
		t.Fatalf("OriginAttr(nil) = %v, want zero Attr", a)
	}
	if a := OriginAttr(errors.New("plain")); !a.Equal(slog.Attr{}) {
		t.Fatalf("OriginAttr(plain) = %v, want zero Attr", a)
	}

	err := &url.Error{Op: "Post", URL: keyURL, Err: context.DeadlineExceeded}
	ea := ErrAttr(err)
	if ea.Value.Kind() != slog.KindString || ea.Key != "error" || ea.Value.String() != ErrCatTimeout {
		t.Fatalf("ErrAttr = (%q, %v, %q), want (\"error\", KindString, %q)", ea.Key, ea.Value.Kind(), ea.Value.String(), ErrCatTimeout)
	}
	oa := OriginAttr(err)
	if oa.Value.Kind() != slog.KindString || oa.Key != "origin" || oa.Value.String() != "https://api.example.test" {
		t.Fatalf("OriginAttr = (%q, %v, %q), want (\"origin\", KindString, \"https://api.example.test\")", oa.Key, oa.Value.Kind(), oa.Value.String())
	}
}
