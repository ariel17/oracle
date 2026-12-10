package github

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

// PRDetails is what the explainer needs about a PR, and the commits its
// specs are read at (#12).
type PRDetails struct {
	Number  int
	Title   string
	Body    string
	BaseSHA string
	HeadSHA string
}

// PR returns a pull request's title, description, and base and head SHAs.
func (c *Client) PR(ctx context.Context, tok Token, owner, repo string, number int) (PRDetails, error) {
	resp, err := c.get(ctx, "pull_request", fmt.Sprintf("/repos/%s/%s/pulls/%d", esc(owner), esc(repo), number), tok)
	if err != nil {
		return PRDetails{}, err
	}
	defer resp.Body.Close()
	var out struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		Base   struct {
			SHA string `json:"sha"`
		} `json:"base"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return PRDetails{}, fmt.Errorf("github: pull request: decode: %w", err)
	}
	return PRDetails{Number: out.Number, Title: out.Title, Body: out.Body, BaseSHA: out.Base.SHA, HeadSHA: out.Head.SHA}, nil
}

// FileStatus is how a PR changes a file.
type FileStatus string

// File statuses, as the REST API reports them (copied and changed included).
const (
	FileAdded    FileStatus = "added"
	FileModified FileStatus = "modified"
	FileRenamed  FileStatus = "renamed"
	FileRemoved  FileStatus = "removed"
	FileCopied   FileStatus = "copied"
	FileChanged  FileStatus = "changed"
)

// SpecFile is a spec a PR touches.
type SpecFile struct {
	Path         string
	PreviousPath string // for renames: the path at the base commit
	Status       FileStatus
	Additions    int
	Deletions    int
}

// Walkable reports whether the file exists at the head commit.
func (f SpecFile) Walkable() bool { return f.Status != FileRemoved }

// BasePath is the file's path at the base commit, or "" if it didn't exist.
func (f SpecFile) BasePath() string {
	switch f.Status {
	case FileAdded, FileCopied:
		return ""
	case FileRenamed:
		return f.PreviousPath
	default:
		return f.Path
	}
}

// SpecFiles lists the spec files a PR changes (REST, 100 per page; GitHub
// caps the listing at 3000 files).
func (c *Client) SpecFiles(ctx context.Context, tok Token, owner, repo string, number int, specs SpecMatcher) ([]SpecFile, error) {
	var out []SpecFile
	for page := 1; ; page++ {
		p := fmt.Sprintf("/repos/%s/%s/pulls/%d/files?per_page=100&page=%d", esc(owner), esc(repo), number, page)
		resp, err := c.get(ctx, "pull_request_files", p, tok)
		if err != nil {
			return nil, err
		}
		var files []struct {
			Filename         string `json:"filename"`
			PreviousFilename string `json:"previous_filename"`
			Status           string `json:"status"`
			Additions        int    `json:"additions"`
			Deletions        int    `json:"deletions"`
		}
		err = json.NewDecoder(resp.Body).Decode(&files)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("github: pull request files: decode: %w", err)
		}
		for _, f := range files {
			if !specs.Match(f.Filename) && !(f.PreviousFilename != "" && specs.Match(f.PreviousFilename)) {
				continue
			}
			out = append(out, SpecFile{
				Path: f.Filename, PreviousPath: f.PreviousFilename, Status: FileStatus(f.Status),
				Additions: f.Additions, Deletions: f.Deletions,
			})
		}
		if len(files) < 100 || page >= 30 {
			return out, nil
		}
	}
}

// ---------------------------------------------------------------- SpecSource

// TokenFunc returns the current token (Session.Current, typically).
type TokenFunc func(ctx context.Context) (Token, error)

// SpecSource implements ports.SpecSource for files in a repository at a
// commit. Content at a SHA never changes, so it is cached in memory by
// (host, owner, repo, path, sha); re-opening a PR at the same head reads no
// files from GitHub again (#12). Persistent caching comes with the store (#8).
type SpecSource struct {
	client *Client
	token  TokenFunc

	mu    sync.Mutex
	cache map[ports.SpecRef]ports.Spec
}

var _ ports.SpecSource = (*SpecSource)(nil)

// NewSpecSource returns a spec source.
func NewSpecSource(client *Client, token TokenFunc) *SpecSource {
	return &SpecSource{client: client, token: token, cache: map[ports.SpecRef]ports.Spec{}}
}

// Fetch implements ports.SpecSource.
func (s *SpecSource) Fetch(ctx context.Context, ref ports.SpecRef) (ports.Spec, error) {
	if ref.Source != domain.SourcePR || ref.Owner == "" || ref.Repo == "" || ref.Path == "" || ref.SHA == "" {
		return ports.Spec{}, fmt.Errorf("github: spec ref needs a PR source, owner, repo, path and sha")
	}
	if ref.Host == "" {
		ref.Host = s.client.Host()
	}
	s.mu.Lock()
	cached, ok := s.cache[ref]
	s.mu.Unlock()
	if ok {
		s.client.cfg.Metrics.Add(ctx, ports.MetricSpecFetchCache, 1, ports.A("cache.hit", "true"))
		return cached, nil
	}
	s.client.cfg.Metrics.Add(ctx, ports.MetricSpecFetchCache, 1, ports.A("cache.hit", "false"))

	tok, err := s.token(ctx)
	if err != nil {
		return ports.Spec{}, err
	}
	content, err := s.client.FileAt(ctx, tok, ref.Owner, ref.Repo, ref.Path, ref.SHA)
	if err != nil {
		return ports.Spec{}, err
	}
	sum := sha256.Sum256(content)
	spec := ports.Spec{Ref: ref, Title: titleOf(ref.Path, content), Content: content, ContentHash: hex.EncodeToString(sum[:])}
	s.mu.Lock()
	s.cache[ref] = spec
	s.mu.Unlock()
	return spec, nil
}

// FileAt returns a file's raw content at a commit. The contents API inlines
// files up to 1 MB; larger ones come back with encoding "none" and are read
// through the blob API instead.
func (c *Client) FileAt(ctx context.Context, tok Token, owner, repo, file, sha string) ([]byte, error) {
	p := fmt.Sprintf("/repos/%s/%s/contents/%s?ref=%s", esc(owner), esc(repo), escPath(file), url.QueryEscape(sha))
	resp, err := c.get(ctx, "contents", p, tok)
	if err != nil {
		return nil, err
	}
	var out struct {
		Type     string `json:"type"`
		SHA      string `json:"sha"`
		Size     int64  `json:"size"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	err = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("github: contents: decode: %w", err)
	}
	if out.Type != "" && out.Type != "file" {
		return nil, fmt.Errorf("github: %s is a %s, not a file", file, out.Type)
	}
	if out.Encoding == "base64" {
		return decodeBase64(out.Content)
	}
	if out.SHA == "" {
		return nil, errors.New("github: contents: no blob sha for a large file")
	}
	return c.blob(ctx, tok, owner, repo, out.SHA)
}

func (c *Client) blob(ctx context.Context, tok Token, owner, repo, sha string) ([]byte, error) {
	resp, err := c.get(ctx, "blob", fmt.Sprintf("/repos/%s/%s/git/blobs/%s", esc(owner), esc(repo), esc(sha)), tok)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("github: blob: decode: %w", err)
	}
	if out.Encoding != "base64" {
		return []byte(out.Content), nil
	}
	return decodeBase64(out.Content)
}

func decodeBase64(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(s))
	if err != nil {
		return nil, fmt.Errorf("github: decode base64: %w", err)
	}
	return b, nil
}

// titleOf is the first Markdown heading, or the file name.
func titleOf(file string, content []byte) string {
	for _, line := range strings.SplitN(string(content), "\n", 40) {
		if t, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok && strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	}
	return strings.TrimSuffix(path.Base(file), path.Ext(file))
}

func esc(s string) string { return url.PathEscape(s) }

func escPath(p string) string {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// ParseRepo accepts "owner/repo", "https://HOST/owner/repo(.git)" or
// "git@HOST:owner/repo.git" and returns owner and repo (#10).
func ParseRepo(s string) (owner, repo string, err error) {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	if rest, ok := strings.CutPrefix(s, "git@"); ok {
		if _, p, ok := strings.Cut(rest, ":"); ok {
			s = p
		}
	} else if u, perr := url.Parse(s); perr == nil && u.Host != "" {
		s = strings.Trim(u.Path, "/")
	}
	parts := strings.Split(s, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("github: %q is not owner/repo or a repository URL", s)
	}
	for _, p := range parts[:2] {
		if strings.ContainsAny(p, " ?#") {
			return "", "", fmt.Errorf("github: %q is not a valid repository name", p)
		}
	}
	return parts[0], parts[1], nil
}
