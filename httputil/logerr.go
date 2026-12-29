package httputil

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"syscall"
)

// Allowlisted failure categories returned by [ErrCategory]. Every non-nil
// error maps to one of these fixed low-cardinality strings so free error text
// (which can carry URL paths, query keys, malformed redirect Locations, or
// custom MarshalJSON/LogValuer payloads) never reaches a log sink.
const (
	ErrCatCanceled          = "canceled"
	ErrCatTimeout           = "timeout"
	ErrCatSSRFBlocked       = "ssrf_blocked"
	ErrCatTLS               = "tls"
	ErrCatDNS               = "dns"
	ErrCatConnectionRefused = "connection_refused"
	ErrCatConnectionReset   = "connection_reset"
	ErrCatUnreachable       = "unreachable"
	ErrCatNetwork           = "network"
	ErrCatInvalidURL        = "invalid_url"
	ErrCatRedirect          = "redirect"
	ErrCatProtocol          = "protocol"
	ErrCatEOF               = "eof"
	ErrCatClosed            = "closed"
	ErrCatJSON              = "json"
	ErrCatPermission        = "permission"
	ErrCatNotFound          = "not_found"
	ErrCatRequest           = "request"
	ErrCatUnknown           = "unknown"
)

const maxErrorWalkDepth = 64

// ErrCategory classifies err into a closed allowlist of low-cardinality
// failure category strings. It inspects only structured Go error types and
// sentinels (walking both single-unwrap chains and errors.Join trees) and
// never calls err.Error(), json.Marshaler, or slog.LogValuer.
//
// Returns "" for a nil error and [ErrCatUnknown] ("unknown") for any error
// outside the known classes.
func ErrCategory(err error) string {
	if err == nil {
		return ""
	}
	if cat := classifyContextAndGuard(err); cat != "" {
		return cat
	}
	if classifyTLS(err) {
		return ErrCatTLS
	}
	if cat := classifyNet(err); cat != "" {
		return cat
	}
	if cat := classifyIOAndJSON(err); cat != "" {
		return cat
	}
	if cat := classifyHTTPAndURL(err); cat != "" {
		return cat
	}
	return ErrCatUnknown
}

// ErrOrigin extracts the log-safe origin (scheme://host[:port] via [ForLog])
// from any *url.Error in err's unwrap tree, walking both Unwrap() error chains
// and Unwrap() []error trees (such as errors.Join). Returns "" when no
// *url.Error with a non-empty URL is present.
func ErrOrigin(err error) string {
	if err == nil {
		return ""
	}
	var fallback string
	var found string
	walkErrors(err, 0, func(cur error) bool {
		rawURL := urlFromNode(cur)
		if rawURL == "" {
			return true
		}
		origin := ForLog(rawURL)
		if origin != unparseable {
			found = origin
			return false
		}
		if fallback == "" {
			fallback = origin
		}
		return true
	})
	if found != "" {
		return found
	}
	return fallback
}

func urlFromNode(cur error) string {
	if ue, ok := cur.(*url.Error); ok { //nolint:errorlint // walkErrors visits every node in the unwrap tree
		return ue.URL
	}
	if asErr, ok := cur.(interface{ As(any) bool }); ok {
		var ue *url.Error
		if asErr.As(&ue) && ue != nil {
			return ue.URL
		}
	}
	return ""
}

// ErrAttr returns a log-safe slog.Attr named "error" holding [ErrCategory](err)
// as a plain string (slog.KindString). Neither TextHandler nor JSONHandler ever
// invokes err.Error(), json.Marshaler, or slog.LogValuer on the underlying
// error. Returns the zero slog.Attr (which slog omits) when err is nil.
func ErrAttr(err error) slog.Attr {
	if err == nil {
		return slog.Attr{}
	}
	return slog.String("error", ErrCategory(err))
}

// OriginAttr returns a log-safe slog.Attr named "origin" holding
// [ErrOrigin](err) as a plain string, or the zero slog.Attr (which slog omits)
// when err carries no *url.Error. Log sinks that already hold the request URL
// can emit slog.String("url", httputil.ForLog(rawURL)) alongside [ErrAttr];
// sinks that receive only an error pair OriginAttr(err) with ErrAttr(err).
func OriginAttr(err error) slog.Attr {
	origin := ErrOrigin(err)
	if origin == "" {
		return slog.Attr{}
	}
	return slog.String("origin", origin)
}

func classifyContextAndGuard(err error) string {
	switch {
	case errors.Is(err, ErrSSRFBlocked):
		return ErrCatSSRFBlocked
	case errors.Is(err, context.Canceled):
		return ErrCatCanceled
	case errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, os.ErrDeadlineExceeded),
		errors.Is(err, http.ErrHandlerTimeout):
		return ErrCatTimeout
	default:
		return ""
	}
}

func classifyTLS(err error) bool {
	var (
		recErr    tls.RecordHeaderError
		certVer   *tls.CertificateVerificationError
		alertErr  tls.AlertError
		unkAuth   x509.UnknownAuthorityError
		hostErr   x509.HostnameError
		certInv   x509.CertificateInvalidError
		sysRoots  x509.SystemRootsError
		insecAlg  x509.InsecureAlgorithmError
		constrErr x509.ConstraintViolationError
		unhandExt x509.UnhandledCriticalExtension
	)
	return errors.As(err, &recErr) ||
		errors.As(err, &certVer) ||
		errors.As(err, &alertErr) ||
		errors.As(err, &unkAuth) ||
		errors.As(err, &hostErr) ||
		errors.As(err, &certInv) ||
		errors.As(err, &sysRoots) ||
		errors.As(err, &insecAlg) ||
		errors.As(err, &constrErr) ||
		errors.As(err, &unhandExt)
}

func classifyNet(err error) string {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsTimeout {
			return ErrCatTimeout
		}
		return ErrCatDNS
	}
	if cat := classifySyscallNet(err); cat != "" {
		return cat
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ErrCatTimeout
	}
	if errors.Is(err, net.ErrClosed) {
		return ErrCatClosed
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return ErrCatNetwork
	}
	var addrErr *net.AddrError
	if errors.As(err, &addrErr) {
		return ErrCatNetwork
	}
	return ""
}

func classifySyscallNet(err error) string {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return ErrCatConnectionRefused
	case errors.Is(err, syscall.ECONNRESET),
		errors.Is(err, syscall.EPIPE),
		errors.Is(err, syscall.ECONNABORTED):
		return ErrCatConnectionReset
	case errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ENETUNREACH):
		return ErrCatUnreachable
	case errors.Is(err, syscall.ETIMEDOUT):
		return ErrCatTimeout
	default:
		return ""
	}
}

func classifyIOAndJSON(err error) string {
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return ErrCatEOF
	case errors.Is(err, io.ErrClosedPipe):
		return ErrCatClosed
	case errors.Is(err, os.ErrPermission):
		return ErrCatPermission
	case errors.Is(err, os.ErrNotExist):
		return ErrCatNotFound
	}
	var (
		synErr    *json.SyntaxError
		typeErr   *json.UnmarshalTypeError
		unsupType *json.UnsupportedTypeError
		unsupVal  *json.UnsupportedValueError
		marshErr  *json.MarshalerError
	)
	if errors.As(err, &synErr) ||
		errors.As(err, &typeErr) ||
		errors.As(err, &unsupType) ||
		errors.As(err, &unsupVal) ||
		errors.As(err, &marshErr) {
		return ErrCatJSON
	}
	return ""
}

func classifyHTTPAndURL(err error) string {
	switch {
	case errors.Is(err, http.ErrUseLastResponse):
		return ErrCatRedirect
	case errors.Is(err, http.ErrBodyReadAfterClose),
		errors.Is(err, http.ErrBodyNotAllowed),
		errors.Is(err, http.ErrContentLength),
		errors.Is(err, http.ErrShortBody),
		errors.Is(err, http.ErrUnexpectedTrailer),
		errors.Is(err, http.ErrMissingBoundary),
		errors.Is(err, http.ErrNotMultipart),
		errors.Is(err, http.ErrHeaderTooLong),
		errors.Is(err, http.ErrLineTooLong):
		return ErrCatProtocol
	}
	var (
		escErr  url.EscapeError
		hostErr url.InvalidHostError
	)
	if errors.As(err, &escErr) || errors.As(err, &hostErr) {
		return ErrCatInvalidURL
	}
	if hasURLParseError(err) {
		return ErrCatInvalidURL
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return ErrCatRequest
	}
	return ""
}

func hasURLParseError(err error) bool {
	found := false
	walkErrors(err, 0, func(cur error) bool {
		if ue, ok := cur.(*url.Error); ok && ue.Op == "parse" { //nolint:errorlint // walkErrors visits every node in the unwrap tree
			found = true
			return false
		}
		return true
	})
	return found
}

// walkErrors visits err and its unwrap descendants (both Unwrap() error and
// Unwrap() []error) in depth-first order. Returning false from fn stops the
// traversal.
func walkErrors(err error, depth int, fn func(error) bool) bool {
	if err == nil || depth >= maxErrorWalkDepth {
		return true
	}
	if !fn(err) {
		return false
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return walkErrors(u.Unwrap(), depth+1, fn)
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			if !walkErrors(child, depth+1, fn) {
				return false
			}
		}
	}
	return true
}
