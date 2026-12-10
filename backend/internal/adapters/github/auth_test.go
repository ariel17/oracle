package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

const rawToken = "ghu_TestToken0123456789"

type fixtureServer struct {
	mu       sync.Mutex
	polls    []string // device-flow poll answers, consumed in order
	authSeen []string
	srv      *httptest.Server
}

func newServer(t *testing.T, polls ...string) *fixtureServer {
	t.Helper()
	f := &fixtureServer{polls: polls}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/device/code", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("client_id") != "Iv1.test" || r.Form.Has("scope") {
			http.Error(w, "bad request", 400)
			return
		}
		fmt.Fprint(w, `{"device_code":"dc-1","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`)
	})
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("device_code") != "dc-1" || r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" {
			http.Error(w, "bad request", 400)
			return
		}
		f.mu.Lock()
		next := f.polls[0]
		f.polls = f.polls[1:]
		f.mu.Unlock()
		if next == "token" {
			fmt.Fprintf(w, `{"access_token":%q,"token_type":"bearer","scope":""}`, rawToken)
			return
		}
		fmt.Fprintf(w, `{"error":%q,"interval":10}`, next)
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.authSeen = append(f.authSeen, r.Header.Get("Authorization"))
		f.mu.Unlock()
		switch r.Header.Get("Authorization") {
		case "Bearer " + rawToken:
			w.Header().Set("X-OAuth-Scopes", "")
		case "Bearer classic":
			w.Header().Set("X-OAuth-Scopes", "repo, read:org, workflow")
		default:
			w.WriteHeader(401)
			fmt.Fprint(w, `{"message":"Bad credentials"}`)
			return
		}
		b, _ := os.ReadFile("testdata/user.json")
		_, _ = w.Write(b)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func testClient(t *testing.T, f *fixtureServer, m *fakes.Metrics, slept *[]time.Duration) *Client {
	t.Helper()
	t.Cleanup(func() {
		if v := m.Violations(); len(v) > 0 {
			t.Errorf("metric violations: %v", v)
		}
	})
	return New(Config{
		APIURL: f.srv.URL, WebURL: f.srv.URL, ClientID: "Iv1.test", Metrics: m,
		Sleep: func(ctx context.Context, d time.Duration) error {
			if slept != nil {
				*slept = append(*slept, d)
			}
			return ctx.Err()
		},
	})
}

func TestDeviceFlow(t *testing.T) {
	tests := []struct {
		name      string
		polls     []string
		wantErr   error
		wantSleep []time.Duration
		result    string
	}{
		{"authorized after pending", []string{"authorization_pending", "token"}, nil, []time.Duration{5 * time.Second, 5 * time.Second}, "ok"},
		{"slow down raises the interval", []string{"slow_down", "token"}, nil, []time.Duration{5 * time.Second, 10 * time.Second}, "ok"},
		{"denied", []string{"authorization_pending", "access_denied"}, ErrDenied, nil, "denied"},
		{"expired", []string{"expired_token"}, ErrExpired, nil, "expired"},
		{"unknown error", []string{"unsupported_grant_type"}, nil, nil, "error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := fakes.NewMetrics()
			var slept []time.Duration
			c := testClient(t, newServer(t, tt.polls...), m, &slept)
			dc, err := c.StartDeviceFlow(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if dc.UserCode != "WDJB-MJHT" || dc.VerificationURI != "https://github.com/login/device" || dc.Interval != 5*time.Second {
				t.Fatalf("device code = %+v", dc)
			}
			tok, err := c.PollDeviceFlow(context.Background(), dc)
			switch {
			case tt.result == "ok":
				if err != nil || tok.Reveal() != rawToken {
					t.Fatalf("token = %v, %v", tok, err)
				}
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			default:
				if err == nil {
					t.Fatal("want error")
				}
			}
			if tt.wantSleep != nil && fmt.Sprint(slept) != fmt.Sprint(tt.wantSleep) {
				t.Errorf("slept %v, want %v", slept, tt.wantSleep)
			}
			if got := m.Sum(ports.MetricGitHubAuth, ports.A("auth.method", "device"), ports.A("auth.result", tt.result)); got != 1 {
				t.Errorf("auth metric %s = %v", tt.result, got)
			}
		})
	}
}

func TestDeviceFlowNeedsClientIDAndStopsOnCancel(t *testing.T) {
	f := newServer(t, "authorization_pending")
	if _, err := New(Config{WebURL: f.srv.URL}).StartDeviceFlow(context.Background()); !errors.Is(err, ErrNoClientID) {
		t.Errorf("err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := testClient(t, f, fakes.NewMetrics(), nil)
	if _, err := c.PollDeviceFlow(ctx, DeviceCode{deviceCode: "dc-1", Interval: time.Second}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestValidate(t *testing.T) {
	m := fakes.NewMetrics()
	f := newServer(t)
	c := testClient(t, f, m, nil)
	ctx := context.Background()

	u, err := c.Validate(ctx, NewToken(" "+rawToken+"\n"), MethodToken)
	if err != nil || u.Login != "octo-reader" || len(u.BroadScopes) != 0 {
		t.Fatalf("Validate = %+v, %v", u, err)
	}
	u, err = c.Validate(ctx, NewToken("classic"), MethodGH)
	if err != nil || strings.Join(u.BroadScopes, ",") != "repo,workflow" {
		t.Fatalf("classic scopes = %+v, %v", u, err)
	}
	if _, err := c.Validate(ctx, NewToken("revoked"), MethodToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked: %v", err)
	}
	if _, err := c.Validate(ctx, Token{}, MethodToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("empty: %v", err)
	}
	if f.authSeen[0] != "Bearer "+rawToken {
		t.Errorf("Authorization = %q", f.authSeen[0])
	}
	if got := m.Sum(ports.MetricGitHubAuth, ports.A("auth.result", "unauthorized")); got != 2 {
		t.Errorf("unauthorized count = %v", got)
	}
	if n := len(m.Points(ports.MetricGitHubRequest, ports.A("github.operation", "user"), ports.A("error.type", "unauthorized"))); n != 1 {
		t.Errorf("request metric points = %d", n)
	}
}

func TestTokenNeverPrints(t *testing.T) {
	tok := NewToken(rawToken)
	b, _ := json.Marshal(struct{ T Token }{tok})
	for _, s := range []string{fmt.Sprint(tok), fmt.Sprintf("%v %+v %#v %s %q", tok, tok, tok, tok, tok), string(b)} {
		if strings.Contains(s, rawToken) {
			t.Errorf("token leaked: %s", s)
		}
	}
	if tok.Reveal() != rawToken {
		t.Error("Reveal")
	}
}

func TestTokenFromGH(t *testing.T) {
	f := newServer(t)
	m := fakes.NewMetrics()
	c := New(Config{WebURL: "https://ghe.example.com", APIURL: f.srv.URL, Metrics: m})
	var argv []string
	tok, err := c.TokenFromGH(context.Background(), func(_ context.Context, _ string, name string, args ...string) (string, error) {
		argv = append([]string{name}, args...)
		return rawToken + "\n", nil
	})
	if err != nil || tok.Reveal() != rawToken {
		t.Fatalf("token = %v, %v", tok, err)
	}
	if strings.Join(argv, " ") != "gh auth token --hostname ghe.example.com" {
		t.Errorf("argv = %q", argv)
	}
	_, err = c.TokenFromGH(context.Background(), func(context.Context, string, string, ...string) (string, error) {
		return "", errors.New("gh: not found")
	})
	if err == nil {
		t.Error("missing gh accepted")
	}
	_, err = c.TokenFromGH(context.Background(), func(context.Context, string, string, ...string) (string, error) { return "\n", nil })
	if err == nil {
		t.Error("signed-out gh accepted")
	}
	if got := m.Sum(ports.MetricGitHubAuth, ports.A("auth.method", "gh")); got != 2 {
		t.Errorf("gh failures counted = %v", got)
	}
	if v := m.Violations(); len(v) > 0 {
		t.Error(v)
	}
}

func TestSession(t *testing.T) {
	f := newServer(t)
	secrets := fakes.NewSecrets()
	s := NewSession(testClient(t, f, fakes.NewMetrics(), nil), secrets)
	ctx := context.Background()

	if _, _, err := s.Current(ctx); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("no token: %v", err)
	}
	if _, err := s.SignIn(ctx, NewToken("revoked"), MethodToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("bad token signed in: %v", err)
	}
	if _, err := secrets.Get(ctx, SecretKey); !errors.Is(err, ports.ErrNotFound) {
		t.Fatal("a rejected token was stored")
	}
	if u, err := s.SignIn(ctx, NewToken(rawToken), MethodToken); err != nil || u.Login != "octo-reader" {
		t.Fatalf("SignIn = %+v, %v", u, err)
	}
	tok, u, err := s.Current(ctx)
	if err != nil || tok.Reveal() != rawToken || u.Login != "octo-reader" {
		t.Fatalf("Current = %v %+v %v", tok, u, err)
	}

	// Revoked later: the stored token stops working.
	_ = secrets.Set(ctx, SecretKey, "revoked")
	if _, _, err := s.Current(ctx); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked token: %v", err)
	}
	if err := s.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Get(ctx, SecretKey); !errors.Is(err, ports.ErrNotFound) {
		t.Fatal("sign out left the token")
	}

	secrets.Err = errors.New("keychain locked")
	if _, _, err := s.Current(ctx); err == nil || errors.Is(err, ErrUnauthorized) {
		t.Errorf("keychain error: %v", err)
	}
	if err := s.SignOut(ctx); err == nil {
		t.Error("sign-out error swallowed")
	}
	if _, err := s.SignIn(ctx, NewToken(rawToken), MethodToken); err == nil {
		t.Error("store error swallowed")
	}
}

func TestErrAttrAndHost(t *testing.T) {
	for err, want := range map[error]string{
		ErrUnauthorized:                "unauthorized",
		&APIError{Status: 403}:         "forbidden",
		&RateLimitError{}:              "rate_limited",
		ports.ErrNotFound:              "not_found",
		&APIError{Status: 500}:         "http",
		context.DeadlineExceeded:       "deadline_exceeded",
		errors.New("connection reset"): "error",
	} {
		if got := errAttr(err); len(got) != 1 || got[0].Value != want {
			t.Errorf("errAttr(%v) = %v, want %s", err, got, want)
		}
	}
	if New(Config{}).Host() != "github.com" {
		t.Error("default host")
	}
}
