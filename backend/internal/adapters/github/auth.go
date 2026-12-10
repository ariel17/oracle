// Package github is Oracle's GitHub adapter: authentication now, and the
// project, PR and spec sources next (#10–#12). Access is read-only
// (NFR-07): the device flow uses a GitHub App whose only permissions are
// Contents, Pull requests and Metadata, all read.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// Defaults for github.com. GitHub Enterprise Server sets both URLs.
const (
	DefaultAPIURL = "https://api.github.com"
	DefaultWebURL = "https://github.com"
	SecretKey     = "github-token" // key in ports.Secrets
)

// Errors a caller turns into UI states.
var (
	ErrUnauthorized = errors.New("github: token is invalid, expired or revoked; sign in again")
	ErrDenied       = errors.New("github: authorization was denied")
	ErrExpired      = errors.New("github: the device code expired before it was authorized")
	ErrNoClientID   = errors.New("github: no OAuth client id configured for the device flow (see docs/github-auth.md)")
)

// Token is a GitHub access token. It prints as [redacted] in every format
// and as JSON, so it can't end up in a log or an IPC frame by accident.
type Token struct{ value string }

// NewToken wraps a raw token, trimming whitespace.
func NewToken(raw string) Token { return Token{value: strings.TrimSpace(raw)} }

// Reveal returns the raw token, for the Authorization header and the keychain.
func (t Token) Reveal() string { return t.value }

// Empty reports whether there is no token.
func (t Token) Empty() bool { return t.value == "" }

func (Token) String() string   { return "[redacted]" }
func (Token) GoString() string { return "github.Token{[redacted]}" }

// MarshalJSON implements json.Marshaler.
func (Token) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }

// Method is how a token was obtained.
type Method string

// Sign-in methods (#9).
const (
	MethodDevice Method = "device"
	MethodToken  Method = "token"
	MethodGH     Method = "gh"
)

// Config configures the client.
type Config struct {
	APIURL     string // default DefaultAPIURL; GHES: https://HOST/api/v3
	WebURL     string // default DefaultWebURL; GHES: https://HOST
	ClientID   string // GitHub App client id for the device flow
	HTTPClient *http.Client
	Metrics    ports.Metrics
	// Sleep waits between device-flow polls; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Client talks to the GitHub API.
type Client struct{ cfg Config }

// New returns a client.
func New(cfg Config) *Client {
	if cfg.APIURL == "" {
		cfg.APIURL = DefaultAPIURL
	}
	if cfg.WebURL == "" {
		cfg.WebURL = DefaultWebURL
	}
	cfg.APIURL = strings.TrimRight(cfg.APIURL, "/")
	cfg.WebURL = strings.TrimRight(cfg.WebURL, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.Metrics == nil {
		cfg.Metrics = ports.NoopMetrics{}
	}
	if cfg.Sleep == nil {
		cfg.Sleep = sleep
	}
	return &Client{cfg: cfg}
}

// Host is the web host, for `gh auth token --hostname`.
func (c *Client) Host() string {
	if u, err := url.Parse(c.cfg.WebURL); err == nil && u.Host != "" {
		return u.Host
	}
	return "github.com"
}

// ---------------------------------------------------------------- device flow

// DeviceCode is what the UI shows while the user authorizes Oracle.
type DeviceCode struct {
	UserCode        string
	VerificationURI string
	ExpiresIn       time.Duration
	Interval        time.Duration

	deviceCode string
}

// StartDeviceFlow requests a device code. No scopes are requested: a GitHub
// App's token carries only the app's read-only permissions.
func (c *Client) StartDeviceFlow(ctx context.Context) (DeviceCode, error) {
	if c.cfg.ClientID == "" {
		return DeviceCode{}, ErrNoClientID
	}
	var out struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
		Error           string `json:"error"`
	}
	if err := c.postForm(ctx, "/login/device/code", url.Values{"client_id": {c.cfg.ClientID}}, &out); err != nil {
		return DeviceCode{}, err
	}
	if out.Error != "" || out.DeviceCode == "" {
		return DeviceCode{}, fmt.Errorf("github: device code: %s", orUnknown(out.Error))
	}
	return DeviceCode{
		UserCode: out.UserCode, VerificationURI: out.VerificationURI,
		ExpiresIn: time.Duration(out.ExpiresIn) * time.Second, Interval: time.Duration(max(out.Interval, 1)) * time.Second,
		deviceCode: out.DeviceCode,
	}, nil
}

// PollDeviceFlow waits until the user authorizes, denies, or the code
// expires, following the server's interval and slow_down responses.
func (c *Client) PollDeviceFlow(ctx context.Context, dc DeviceCode) (Token, error) {
	tok, err := c.pollDeviceFlow(ctx, dc)
	c.countAuth(ctx, MethodDevice, err)
	return tok, err
}

func (c *Client) pollDeviceFlow(ctx context.Context, dc DeviceCode) (Token, error) {
	interval := dc.Interval
	form := url.Values{
		"client_id":   {c.cfg.ClientID},
		"device_code": {dc.deviceCode},
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
	}
	for {
		if err := c.cfg.Sleep(ctx, interval); err != nil {
			return Token{}, fmt.Errorf("github: device flow: %w", err)
		}
		var out struct {
			AccessToken string `json:"access_token"`
			Error       string `json:"error"`
			Interval    int    `json:"interval"`
		}
		if err := c.postForm(ctx, "/login/oauth/access_token", form, &out); err != nil {
			return Token{}, err
		}
		switch out.Error {
		case "":
			if out.AccessToken == "" {
				return Token{}, errors.New("github: device flow: empty token")
			}
			return NewToken(out.AccessToken), nil
		case "authorization_pending":
		case "slow_down":
			interval = max(time.Duration(out.Interval)*time.Second, interval+5*time.Second)
		case "expired_token":
			return Token{}, ErrExpired
		case "access_denied":
			return Token{}, ErrDenied
		default:
			return Token{}, fmt.Errorf("github: device flow: %s", out.Error)
		}
	}
}

// ---------------------------------------------------------------- other methods

// Runner runs a command and returns its stdout (see keychain.ExecRunner).
type Runner func(ctx context.Context, stdin, name string, args ...string) (string, error)

// TokenFromGH reuses the GitHub CLI's token for this host, if gh is
// installed and signed in.
func (c *Client) TokenFromGH(ctx context.Context, run Runner) (Token, error) {
	out, err := run(ctx, "", "gh", "auth", "token", "--hostname", c.Host())
	if err != nil {
		c.countAuth(ctx, MethodGH, err)
		return Token{}, fmt.Errorf("github: gh auth token: %w", err)
	}
	tok := NewToken(out)
	if tok.Empty() {
		c.countAuth(ctx, MethodGH, ErrUnauthorized)
		return Token{}, errors.New("github: gh is not signed in")
	}
	return tok, nil
}

// ---------------------------------------------------------------- validation

// User is who a token belongs to.
type User struct {
	Login string
	// BroadScopes lists classic OAuth scopes that grant write access (a
	// pasted classic token or gh's own token). The UI warns about them;
	// Oracle itself only ever reads.
	BroadScopes []string
}

// Validate checks a token against the API. A rejected token returns
// ErrUnauthorized, which the UI turns into a sign-in prompt.
func (c *Client) Validate(ctx context.Context, tok Token, method Method) (User, error) {
	u, err := c.validate(ctx, tok)
	c.countAuth(ctx, method, err)
	return u, err
}

func (c *Client) validate(ctx context.Context, tok Token) (User, error) {
	if tok.Empty() {
		return User{}, ErrUnauthorized
	}
	resp, err := c.get(ctx, "user", "/user", tok)
	if err != nil {
		return User{}, err
	}
	defer resp.Body.Close()
	var out struct {
		Login string `json:"login"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return User{}, fmt.Errorf("github: decode user: %w", err)
	}
	return User{Login: out.Login, BroadScopes: broadScopes(resp.Header.Get("X-OAuth-Scopes"))}, nil
}

func broadScopes(header string) []string {
	var out []string
	for _, s := range strings.Split(header, ",") {
		s = strings.TrimSpace(s)
		switch {
		case s == "repo", s == "public_repo", strings.HasPrefix(s, "write:"), strings.HasPrefix(s, "admin:"), s == "delete_repo", s == "workflow":
			out = append(out, s)
		}
	}
	return out
}

// ---------------------------------------------------------------- transport

func (c *Client) get(ctx context.Context, op, path string, tok Token) (*http.Response, error) {
	return c.send(ctx, op, http.MethodGet, c.cfg.APIURL+path, tok, nil)
}

// send makes an authenticated API request and records its duration. Only
// GraphQL queries use POST; Oracle never writes to GitHub.
func (c *Client) send(ctx context.Context, op, method, url string, tok Token, body []byte) (*http.Response, error) {
	start := time.Now()
	resp, err := c.do(ctx, op, method, url, tok, body)
	c.cfg.Metrics.Record(ctx, ports.MetricGitHubRequest, time.Since(start).Seconds(),
		append([]ports.Attr{ports.A("github.operation", op)}, errAttr(err)...)...)
	return resp, err
}

func (c *Client) do(ctx context.Context, op, method, url string, tok Token, body []byte) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, fmt.Errorf("github: %s: %w", op, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+tok.Reveal())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("github: %s: %w", op, ctx.Err())
		}
		return nil, fmt.Errorf("github: %s: %w", op, err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		return nil, ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		if rl := rateLimit(resp); rl != nil {
			return nil, rl
		}
		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("github: %s: %w", op, ports.ErrNotFound)
		}
		return nil, &APIError{Status: resp.StatusCode, Message: apiMessage(data)}
	}
	return resp, nil
}

// RateLimitError means GitHub asked Oracle to slow down. The UI shows it
// and waits until ResetAt before refreshing again (#11).
type RateLimitError struct {
	ResetAt time.Time
}

func (e *RateLimitError) Error() string {
	return "github: rate limited until " + e.ResetAt.Format(time.RFC3339)
}

// rateLimit recognizes primary (403/429 with x-ratelimit-remaining: 0) and
// secondary (retry-after) rate limits.
func rateLimit(resp *http.Response) *RateLimitError {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return nil
	}
	if s := resp.Header.Get("Retry-After"); s != "" {
		if secs, err := strconv.Atoi(s); err == nil {
			return &RateLimitError{ResetAt: time.Now().Add(time.Duration(secs) * time.Second)}
		}
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return &RateLimitError{ResetAt: time.Unix(reset, 0)}
		}
		return &RateLimitError{ResetAt: time.Now().Add(time.Minute)}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return &RateLimitError{ResetAt: time.Now().Add(time.Minute)}
	}
	return nil
}

// APIError is a non-2xx response other than 401.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("github: %d: %s", e.Status, e.Message) }

func apiMessage(body []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &m) == nil && m.Message != "" {
		return m.Message
	}
	return "unexpected response"
}

func (c *Client) postForm(ctx context.Context, path string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.WebURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("github: %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("github: %s: %w", path, ctx.Err())
		}
		return fmt.Errorf("github: %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github: %s: status %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("github: %s: decode: %w", path, err)
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown error"
	}
	return s
}

// ---------------------------------------------------------------- metrics

func (c *Client) countAuth(ctx context.Context, m Method, err error) {
	c.cfg.Metrics.Add(ctx, ports.MetricGitHubAuth, 1, ports.A("auth.method", string(m)), ports.A("auth.result", authResult(err)))
}

func authResult(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, ErrDenied):
		return "denied"
	case errors.Is(err, ErrExpired):
		return "expired"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "error"
	}
}

func errAttr(err error) []ports.Attr {
	if err == nil {
		return nil
	}
	t := "error"
	var (
		apiErr *APIError
		rl     *RateLimitError
	)
	switch {
	case errors.Is(err, ErrUnauthorized):
		t = "unauthorized"
	case errors.As(err, &rl):
		t = "rate_limited"
	case errors.Is(err, ports.ErrNotFound):
		t = "not_found"
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden:
		t = "forbidden"
	case errors.As(err, &apiErr):
		t = "http"
	default:
		if pt := ports.ErrorType(err); pt != "error" {
			t = pt
		}
	}
	return []ports.Attr{ports.A("error.type", t)}
}

// ---------------------------------------------------------------- session

// Session keeps the signed-in token in the keychain (NFR-07).
type Session struct {
	client  *Client
	secrets ports.Secrets
}

// NewSession returns a session over client and secrets.
func NewSession(client *Client, secrets ports.Secrets) *Session {
	return &Session{client: client, secrets: secrets}
}

// SignIn validates tok and stores it. Nothing is stored if it doesn't work.
func (s *Session) SignIn(ctx context.Context, tok Token, method Method) (User, error) {
	u, err := s.client.Validate(ctx, tok, method)
	if err != nil {
		return User{}, err
	}
	if err := s.secrets.Set(ctx, SecretKey, tok.Reveal()); err != nil {
		return User{}, fmt.Errorf("github: store token: %w", err)
	}
	return u, nil
}

// Current returns the stored token, validated. ErrUnauthorized means the UI
// must ask the user to sign in: there is no token, or it no longer works.
func (s *Session) Current(ctx context.Context) (Token, User, error) {
	raw, err := s.secrets.Get(ctx, SecretKey)
	if errors.Is(err, ports.ErrNotFound) {
		return Token{}, User{}, ErrUnauthorized
	}
	if err != nil {
		return Token{}, User{}, fmt.Errorf("github: read token: %w", err)
	}
	tok := NewToken(raw)
	u, err := s.client.validate(ctx, tok)
	if err != nil {
		return Token{}, User{}, err
	}
	return tok, u, nil
}

// SignOut removes the token from the keychain.
func (s *Session) SignOut(ctx context.Context) error {
	if err := s.secrets.Delete(ctx, SecretKey); err != nil {
		return fmt.Errorf("github: sign out: %w", err)
	}
	return nil
}
