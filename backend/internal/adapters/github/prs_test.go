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
	"sync/atomic"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

func serveFixture(t *testing.T, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = w.Write(b)
	}
}

func apiServer(t *testing.T, mux *http.ServeMux) (*Client, *fakes.Metrics) {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	m := fakes.NewMetrics()
	t.Cleanup(func() {
		if v := m.Violations(); len(v) > 0 {
			t.Errorf("metric violations: %v", v)
		}
	})
	return New(Config{APIURL: srv.URL, WebURL: srv.URL, Metrics: m}), m
}

func TestSpecMatcher(t *testing.T) {
	tests := []struct {
		paths []string
		file  string
		want  bool
	}{
		{nil, "README.md", true},
		{nil, "docs/x.MDX", true},
		{nil, "rfcs/1.adoc", true},
		{nil, "a/b.rst", true},
		{nil, "main.go", false},
		{nil, "docs/diagram.png", false},
		{[]string{"docs/", "rfcs"}, "docs/a.md", true},
		{[]string{"docs/", "rfcs"}, "rfcs/1.adoc", true},
		{[]string{"docs/", "rfcs"}, "README.md", false},
		{[]string{"docs"}, "docsite/a.md", false},
		{[]string{"/specs/"}, "specs/a.md", true},
		{[]string{""}, "anything.md", true},
	}
	for _, tt := range tests {
		if got := (SpecMatcher{Paths: tt.paths}).Match(tt.file); got != tt.want {
			t.Errorf("paths %v, %q = %v, want %v", tt.paths, tt.file, got, tt.want)
		}
	}
}

func TestOpenPRs(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Variables["owner"] != "acme" || body.Variables["repo"] != "payments" || body.Variables["first"] != float64(50) || !strings.Contains(body.Query, "states: OPEN") {
			http.Error(w, "bad query", 400)
			return
		}
		if body.Variables["after"] == nil {
			serveFixture(t, "prs_page1.json")(w, r)
			return
		}
		if body.Variables["after"] != "Y3Vyc29yOjI=" {
			http.Error(w, "bad cursor", 400)
			return
		}
		serveFixture(t, "prs_page2.json")(w, r)
	})
	c, m := apiServer(t, mux)
	list, err := c.OpenPRs(context.Background(), NewToken("t"), "acme", "payments", SpecMatcher{Paths: []string{"docs/", "rfcs/"}})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || list.Viewer != "octo-reader" || len(list.PRs) != 3 {
		t.Fatalf("calls %d, list %+v", calls.Load(), list)
	}
	byNum := map[int]PullRequest{}
	for _, pr := range list.PRs {
		byNum[pr.Number] = pr
	}
	if pr := byNum[42]; !pr.ReviewRequested || len(pr.Specs) != 1 || pr.Specs[0] != (PRFile{"docs/webhooks.md", 30, 4}) || pr.Author != "alice" {
		t.Errorf("#42 = %+v", pr)
	}
	if pr := byNum[41]; len(pr.Specs) != 0 || pr.ReviewRequested {
		t.Errorf("#41 = %+v", pr)
	}
	if pr := byNum[40]; pr.Author != "ghost" || !pr.Draft || !pr.MoreFiles || len(pr.Specs) != 1 || pr.Specs[0].Path != "rfcs/0007-retention.adoc" {
		t.Errorf("#40 = %+v (README.md is outside the project's spec paths)", pr)
	}
	if n := len(m.Points(ports.MetricGitHubRequest, ports.A("github.operation", "pull_requests"))); n != 2 {
		t.Errorf("request metrics = %d", n)
	}

	// Default view: spec PRs only, review requests first, then newest.
	got := Select(list.PRs, Filter{})
	if len(got) != 2 || got[0].Number != 42 || got[1].Number != 40 {
		t.Errorf("default = %v", numbers(got))
	}
	if got := Select(list.PRs, Filter{All: true}); fmt.Sprint(numbers(got)) != "[42 41 40]" {
		t.Errorf("all = %v", numbers(got))
	}
	if got := Select(list.PRs, Filter{MyReview: true}); fmt.Sprint(numbers(got)) != "[42]" {
		t.Errorf("my review = %v", numbers(got))
	}
	if got := Select(list.PRs, Filter{Label: "spec", All: true}); fmt.Sprint(numbers(got)) != "[42 40]" {
		t.Errorf("label = %v", numbers(got))
	}
}

func numbers(prs []PullRequest) []int {
	var out []int
	for _, p := range prs {
		out = append(out, p.Number)
	}
	return out
}

func TestOpenPRsErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		check   func(error) bool
	}{
		{"repository not found", serveFixture(t, "prs_not_found.json"), func(err error) bool {
			return err != nil && strings.Contains(err.Error(), "not found or not accessible")
		}},
		{"primary rate limit", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1765400000")
			w.WriteHeader(403)
		}, func(err error) bool {
			var rl *RateLimitError
			return errors.As(err, &rl) && rl.ResetAt.Equal(time.Unix(1765400000, 0))
		}},
		{"secondary rate limit", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(429)
		}, func(err error) bool {
			var rl *RateLimitError
			return errors.As(err, &rl) && time.Until(rl.ResetAt) > 20*time.Second
		}},
		{"graphql rate limit", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"data":null,"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`)
		}, func(err error) bool { var rl *RateLimitError; return errors.As(err, &rl) }},
		{"graphql error", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"errors":[{"type":"INTERNAL","message":"Something went wrong"}]}`)
		}, func(err error) bool { return err != nil && strings.Contains(err.Error(), "Something went wrong") }},
		{"plain forbidden", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"message":"Resource not accessible by integration"}`)
		}, func(err error) bool {
			var apiErr *APIError
			return errors.As(err, &apiErr) && apiErr.Status == 403 && strings.Contains(err.Error(), "not accessible")
		}},
		{"revoked token", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) },
			func(err error) bool { return errors.Is(err, ErrUnauthorized) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /graphql", tt.handler)
			c, _ := apiServer(t, mux)
			_, err := c.OpenPRs(context.Background(), NewToken("t"), "acme", "nope", SpecMatcher{})
			if !tt.check(err) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestGraphQLURL(t *testing.T) {
	if got := New(Config{}).graphqlURL(); got != "https://api.github.com/graphql" {
		t.Error(got)
	}
	if got := New(Config{APIURL: "https://ghe.acme.com/api/v3/"}).graphqlURL(); got != "https://ghe.acme.com/api/graphql" {
		t.Error(got)
	}
}

func TestPRDetailsAndSpecFiles(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/payments/pulls/42", serveFixture(t, "pr_42.json"))
	mux.HandleFunc("GET /repos/acme/payments/pulls/42/files", serveFixture(t, "pr_42_files.json"))
	c, _ := apiServer(t, mux)
	ctx := context.Background()

	pr, err := c.PR(ctx, NewToken("t"), "acme", "payments", 42)
	if err != nil || pr.BaseSHA != "b4se" || pr.HeadSHA != "h3ad" || pr.Title != "Webhooks retry policy" || !strings.Contains(pr.Body, "retry policy") {
		t.Fatalf("PR = %+v, %v", pr, err)
	}
	files, err := c.SpecFiles(ctx, NewToken("t"), "acme", "payments", 42, SpecMatcher{Paths: []string{"docs/"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		path, base string
		status     FileStatus
		walkable   bool
	}{
		{"docs/webhooks.md", "docs/webhooks.md", FileModified, true},
		{"docs/delivery.md", "docs/old-delivery.md", FileRenamed, true},
		{"docs/new-spec.mdx", "", FileAdded, true},
		{"docs/legacy.rst", "docs/legacy.rst", FileRemoved, false},
	}
	if len(files) != len(want) {
		t.Fatalf("files = %+v", files)
	}
	for i, w := range want {
		f := files[i]
		if f.Path != w.path || f.BasePath() != w.base || f.Status != w.status || f.Walkable() != w.walkable {
			t.Errorf("file %d = %+v (base %q, walkable %v), want %+v", i, f, f.BasePath(), f.Walkable(), w)
		}
	}
	if _, err := c.PR(ctx, NewToken("t"), "acme", "payments", 7); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("missing PR: %v", err)
	}
}

func TestSpecFilesPaginates(t *testing.T) {
	var pages []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/big/pulls/1/files", func(w http.ResponseWriter, r *http.Request) {
		pages = append(pages, r.URL.Query().Get("page"))
		n := 100
		if r.URL.Query().Get("page") == "2" {
			n = 3
		}
		var files []map[string]any
		for i := range n {
			files = append(files, map[string]any{"filename": fmt.Sprintf("docs/%s-%d.md", r.URL.Query().Get("page"), i), "status": "added"})
		}
		_ = json.NewEncoder(w).Encode(files)
	})
	c, _ := apiServer(t, mux)
	files, err := c.SpecFiles(context.Background(), NewToken("t"), "acme", "big", 1, SpecMatcher{})
	if err != nil || len(files) != 103 || fmt.Sprint(pages) != "[1 2]" {
		t.Fatalf("files %d, pages %v, %v", len(files), pages, err)
	}
}

func TestSpecSourceFetch(t *testing.T) {
	var contents, blobs atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/payments/contents/docs/webhooks.md", func(w http.ResponseWriter, r *http.Request) {
		contents.Add(1)
		if r.URL.Query().Get("ref") != "h3ad" {
			http.Error(w, "wrong ref", 400)
			return
		}
		serveFixture(t, "contents_small.json")(w, r)
	})
	mux.HandleFunc("GET /repos/acme/payments/contents/docs/big.md", func(w http.ResponseWriter, r *http.Request) {
		contents.Add(1)
		serveFixture(t, "contents_large.json")(w, r)
	})
	mux.HandleFunc("GET /repos/acme/payments/git/blobs/blob2", func(w http.ResponseWriter, r *http.Request) {
		blobs.Add(1)
		serveFixture(t, "blob_large.json")(w, r)
	})
	c, m := apiServer(t, mux)
	var tokenCalls int
	src := NewSpecSource(c, func(context.Context) (Token, error) { tokenCalls++; return NewToken("t"), nil })
	ctx := context.Background()
	ref := ports.SpecRef{Source: domain.SourcePR, Owner: "acme", Repo: "payments", Number: 42, Path: "docs/webhooks.md", SHA: "h3ad"}

	spec, err := src.Fetch(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(spec.Content), "cinco veces") || spec.Title != "Webhooks" || len(spec.ContentHash) != 64 {
		t.Fatalf("spec = %+v", spec)
	}
	again, err := src.Fetch(ctx, ref)
	if err != nil || again.ContentHash != spec.ContentHash || contents.Load() != 1 || tokenCalls != 1 {
		t.Fatalf("second fetch hit GitHub: contents %d, tokens %d, %v", contents.Load(), tokenCalls, err)
	}
	if m.Sum(ports.MetricSpecFetchCache, ports.A("cache.hit", "true")) != 1 {
		t.Error("cache hit not counted")
	}

	big := ref
	big.Path = "docs/big.md"
	spec, err = src.Fetch(ctx, big)
	if err != nil || blobs.Load() != 1 || !strings.HasPrefix(string(spec.Content), "# Big spec") || spec.Title != "Big spec" {
		t.Fatalf("large file via blob: %q, blobs %d, %v", spec.Content, blobs.Load(), err)
	}

	missing := ref
	missing.Path = "docs/nope.md"
	if _, err := src.Fetch(ctx, missing); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("missing file: %v", err)
	}
	if _, err := src.Fetch(ctx, ports.SpecRef{Source: domain.SourceFile, Path: "x.md"}); err == nil {
		t.Error("local ref accepted")
	}
	failing := NewSpecSource(c, func(context.Context) (Token, error) { return Token{}, ErrUnauthorized })
	if _, err := failing.Fetch(ctx, ref); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("no token: %v", err)
	}
}

func TestTitleOf(t *testing.T) {
	if got := titleOf("docs/retention-policy.md", []byte("---\nx: y\n---\nNo heading here.")); got != "retention-policy" {
		t.Error(got)
	}
	if got := titleOf("a.md", []byte("intro\n#  Real Title \n")); got != "Real Title" {
		t.Error(got)
	}
}

func TestParseRepo(t *testing.T) {
	ok := map[string][2]string{
		"acme/payments":                           {"acme", "payments"},
		" acme/payments ":                         {"acme", "payments"},
		"https://github.com/acme/payments":        {"acme", "payments"},
		"https://github.com/acme/payments.git":    {"acme", "payments"},
		"https://github.com/acme/payments/pull/4": {"acme", "payments"},
		"git@github.com:acme/payments.git":        {"acme", "payments"},
		"https://ghe.acme.com/team/specs/":        {"team", "specs"},
	}
	for in, want := range ok {
		o, r, err := ParseRepo(in)
		if err != nil || o != want[0] || r != want[1] {
			t.Errorf("ParseRepo(%q) = %q, %q, %v", in, o, r, err)
		}
	}
	for _, in := range []string{"", "acme", "https://github.com/acme", "acme/ pay", "/payments"} {
		if _, _, err := ParseRepo(in); err == nil {
			t.Errorf("ParseRepo(%q) accepted", in)
		}
	}
}
