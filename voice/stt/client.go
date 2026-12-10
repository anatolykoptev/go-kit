package stt

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

const defaultTimeout = 60 * time.Second

// Client sends audio files to an OpenAI-compatible /v1/audio/transcriptions endpoint.
type Client struct {
	baseURL         string
	language        string
	model           string
	format          string
	http            *http.Client
	punctuate       *bool
	smartFormat     *bool
	diarize         bool
	diarizeSpeakers int
	keywords        []string
	customSpelling  map[string]string
	prompt          string
	retry           *retryConfig
	cb              *circuitBreaker
	apiKey          string
	tempDir         string
	maxDownload     int64
	timeout         time.Duration // set by WithTimeout; applied by applyTimeout
	timeoutSet      bool          // WithTimeout ran in the current option batch
}

// Option configures the Client.
type Option func(*Client)

// WithLanguage sets the transcription language (default: "ru").
func WithLanguage(lang string) Option {
	return func(c *Client) { c.language = lang }
}

// WithModel sets the model name (default: "moonshine-v2").
func WithModel(model string) Option {
	return func(c *Client) { c.model = model }
}

// WithPrompt sets the optional "prompt" form field (OpenAI/Groq): context text
// such as names, tickers or domain words that steers recognition. Keep it short
// (Whisper reads at most about 224 tokens of it) and free of secrets: it is sent
// to the STT provider. An empty string sends no field.
func WithPrompt(prompt string) Option {
	return func(c *Client) { c.prompt = prompt }
}

// With returns a copy of the client with opts applied on top, for per-call
// settings such as a prompt built from the current context. The copy shares the
// HTTP client, retry config and circuit breaker; the original is unchanged.
func (c *Client) With(opts ...Option) *Client {
	cp := *c
	cp.timeoutSet = false // a timeout from an earlier batch is already on c.http
	for _, opt := range opts {
		opt(&cp)
	}
	cp.applyTimeout()
	return &cp
}

// WithFormat sets the response format: "json" or "verbose_json" (default: "json").
func WithFormat(format string) Option {
	return func(c *Client) { c.format = format }
}

// WithTimeout sets the HTTP request timeout (default: 60s). It is order-
// independent: [New] applies it to the HTTP client after all options ran, so a
// later [WithHTTPClient] does not drop it.
func WithTimeout(timeout time.Duration) Option {
	return func(c *Client) { c.timeout, c.timeoutSet = timeout, true }
}

// WithHTTPClient replaces the HTTP client (transport, proxy, TLS, timeout).
// Use it to pass a guarded transport when [Client.TranscribeURL] receives URLs
// you do not control. A timeout set via [WithTimeout] is applied to the new
// client regardless of option order within the same option batch; the
// caller's client is never mutated.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.http = hc
		}
	}
}

// WithMaxDownload caps the size of audio fetched by TranscribeURL (default
// 256 MiB); larger downloads fail with ErrResponseTooLarge. A non-positive n
// silently keeps the default.
func WithMaxDownload(n int64) Option {
	return func(c *Client) { c.maxDownload = n }
}

// WithPunctuate enables or disables automatic punctuation.
func WithPunctuate(v bool) Option {
	return func(c *Client) { c.punctuate = &v }
}

// WithSmartFormat enables or disables smart formatting (numbers, dates, etc.).
func WithSmartFormat(v bool) Option {
	return func(c *Client) { c.smartFormat = &v }
}

// WithDiarize enables speaker diarization.
func WithDiarize(v bool) Option {
	return func(c *Client) { c.diarize = v }
}

// WithDiarizeSpeakers sets the expected number of speakers for diarization.
func WithDiarizeSpeakers(n int) Option {
	return func(c *Client) { c.diarizeSpeakers = n }
}

// WithKeywords sets hint keywords to boost recognition accuracy.
func WithKeywords(kw []string) Option {
	return func(c *Client) { c.keywords = kw }
}

// WithCustomSpelling sets custom spelling corrections (original → corrected).
func WithCustomSpelling(m map[string]string) Option {
	return func(c *Client) { c.customSpelling = m }
}

// WithRetry enables automatic retry with exponential backoff for transient errors.
// maxAttempts is the total number of attempts (including the first) and must satisfy
// 1 <= maxAttempts <= 100 (100 is a generous library ceiling; canonical SDKs use 3).
// baseDelay is the initial wait before the second attempt and must be > 0.
//
// On invalid input, WithRetry panics. This follows the Go convention for
// programmer/configuration errors (cf. regexp.MustCompile, time.Tick) and avoids a
// breaking change to the Option/New signatures, which do not return errors. A panic
// surfaces the misconfiguration loudly at construction time rather than silently
// looping an unbounded number of times or silently clamping the value.
func WithRetry(maxAttempts int, baseDelay time.Duration) Option {
	return WithRetryWithMaxDelay(maxAttempts, baseDelay, 30*time.Second) //nolint:mnd
}

// WithRetryWithMaxDelay is like WithRetry but allows configuring maxDelay
// (the cap on exponential backoff). WithRetry uses a default of 30s.
// maxDelay must be > 0; it may be less than baseDelay (baseDelay is capped
// immediately on the first doubling).
func WithRetryWithMaxDelay(maxAttempts int, baseDelay, maxDelay time.Duration) Option {
	const maxAllowedAttempts = 100 //nolint:mnd
	if maxAttempts < 1 || maxAttempts > maxAllowedAttempts {
		panic(fmt.Sprintf("stt.WithRetry: maxAttempts must be in [1, %d], got %d", maxAllowedAttempts, maxAttempts))
	}
	if baseDelay <= 0 {
		panic(fmt.Sprintf("stt.WithRetry: baseDelay must be > 0, got %v", baseDelay))
	}
	if maxDelay <= 0 {
		panic(fmt.Sprintf("stt.WithRetry: maxDelay must be > 0, got %v", maxDelay))
	}
	return func(c *Client) {
		c.retry = &retryConfig{
			maxAttempts: maxAttempts,
			baseDelay:   baseDelay,
			maxDelay:    maxDelay,
		}
	}
}

// WithCircuitBreaker enables a circuit breaker that stops sending requests after
// maxFails consecutive transient failures until the cooldown period has elapsed.
func WithCircuitBreaker(maxFails int, cooldown time.Duration) Option {
	return func(c *Client) {
		c.cb = &circuitBreaker{
			maxFails: maxFails,
			cooldown: cooldown,
		}
	}
}

// WithAPIKey sets the API key sent as "Authorization: Bearer <key>" on the STT
// server's HTTP requests (transcription, models, health) and on the WebSocket
// upgrade request. It is NOT sent to TranscribeURL download URLs, which are
// arbitrary hosts. Required for OpenAI API; self-hosted servers usually do not
// need it.
func WithAPIKey(key string) Option {
	return func(c *Client) { c.apiKey = key }
}

// WithTempDir sets the directory used for temporary files downloaded by
// TranscribeURL/TranscribeURLVerbose. Defaults to os.TempDir() when unset.
func WithTempDir(dir string) Option {
	return func(c *Client) { c.tempDir = dir }
}

// setAuth sets the Authorization header on an HTTP request if an API key is configured.
func (c *Client) setAuth(req *http.Request) {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
}

// New creates an STT client for the given base URL (e.g. "http://localhost:8000").
func New(baseURL string, opts ...Option) *Client {
	c := &Client{
		baseURL:  baseURL,
		language: "ru",
		model:    "moonshine-v2",
		format:   "json",
		http:     &http.Client{Timeout: defaultTimeout},
	}
	for _, opt := range opts {
		opt(c)
	}
	c.applyTimeout()
	return c
}

// applyTimeout sets the WithTimeout value (zero and negative included, as
// http.Client reads them) on a private copy of the HTTP client, after all
// options of the batch ran, so option order cannot drop the timeout and a
// caller-supplied client is never mutated. Without WithTimeout in the batch the
// HTTP client keeps its own timeout.
func (c *Client) applyTimeout() {
	if !c.timeoutSet {
		return
	}
	hc := *c.http
	hc.Timeout = c.timeout
	c.http = &hc
}

// IsAvailable checks if the STT service is reachable.
// It tries /health first (self-hosted servers), then falls back to /v1/models
// (OpenAI, Groq, and other cloud providers that don't expose /health).
func (c *Client) IsAvailable() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second) //nolint:mnd
	defer cancel()

	// Try /health first (self-hosted servers).
	if c.tryEndpoint(ctx, c.baseURL+"/health") {
		return true
	}
	// Fall back to /v1/models (OpenAI, Groq, etc.).
	return c.tryEndpoint(ctx, c.baseURL+"/v1/models")
}

// tryEndpoint returns true if the given URL responds with HTTP 200.
func (c *Client) tryEndpoint(ctx context.Context, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	c.setAuth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
