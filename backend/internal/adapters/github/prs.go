package github

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// ---------------------------------------------------------------- spec detection

// SpecExtensions are the file types Oracle treats as specs by default.
var specExtensions = []string{".md", ".mdx", ".adoc", ".rst"}

// SpecMatcher decides which repository files are specs (#10, #11): any file
// with a spec extension, restricted to the project's spec paths when it has
// some.
type SpecMatcher struct {
	Paths []string // e.g. "docs/", "specs/"; empty: anywhere
}

// Match reports whether file is a spec.
func (m SpecMatcher) Match(file string) bool {
	if !slices.Contains(specExtensions, strings.ToLower(path.Ext(file))) {
		return false
	}
	if len(m.Paths) == 0 {
		return true
	}
	for _, p := range m.Paths {
		p = strings.TrimPrefix(strings.TrimSpace(p), "/")
		if p == "" {
			return true
		}
		if !strings.HasSuffix(p, "/") {
			p += "/"
		}
		if strings.HasPrefix(file, p) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- open PRs

// PRFile is a file a PR touches.
type PRFile struct {
	Path      string
	Additions int
	Deletions int
}

// PullRequest is one row of the PR list (#11).
type PullRequest struct {
	Number          int
	Title           string
	Author          string
	UpdatedAt       time.Time
	Draft           bool
	Labels          []string
	ReviewRequested bool     // the signed-in user's review is requested
	Specs           []PRFile // spec files it touches
	MoreFiles       bool     // touches more files than one query returns; specs may be incomplete
}

// PRList is a project's open PRs and who is asking.
type PRList struct {
	Viewer string
	PRs    []PullRequest
}

const prPageSize = 50

const openPRsQuery = `query($owner: String!, $repo: String!, $first: Int!, $after: String) {
  viewer { login }
  repository(owner: $owner, name: $repo) {
    pullRequests(states: OPEN, first: $first, after: $after, orderBy: {field: UPDATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        number title updatedAt isDraft
        author { login }
        labels(first: 20) { nodes { name } }
        reviewRequests(first: 30) { nodes { requestedReviewer { ... on User { login } } } }
        files(first: 100) { pageInfo { hasNextPage } nodes { path additions deletions } }
      }
    }
  }
}`

// OpenPRs lists a repository's open PRs with one GraphQL query per page of
// 50, marking the spec files each one touches.
func (c *Client) OpenPRs(ctx context.Context, tok Token, owner, repo string, specs SpecMatcher) (PRList, error) {
	var (
		list  PRList
		after *string
	)
	for {
		body, err := json.Marshal(map[string]any{
			"query":     openPRsQuery,
			"variables": map[string]any{"owner": owner, "repo": repo, "first": prPageSize, "after": after},
		})
		if err != nil {
			return PRList{}, fmt.Errorf("github: pull requests: %w", err)
		}
		var page openPRsResponse
		if err := c.graphql(ctx, "pull_requests", tok, body, &page); err != nil {
			return PRList{}, err
		}
		if page.Data.Repository == nil {
			return PRList{}, fmt.Errorf("github: %s/%s: repository not found or not accessible", owner, repo)
		}
		list.Viewer = page.Data.Viewer.Login
		prs := page.Data.Repository.PullRequests
		for _, n := range prs.Nodes {
			list.PRs = append(list.PRs, n.toPR(list.Viewer, specs))
		}
		if !prs.PageInfo.HasNextPage || prs.PageInfo.EndCursor == "" {
			return list, nil
		}
		cursor := prs.PageInfo.EndCursor
		after = &cursor
	}
}

type openPRsResponse struct {
	Data struct {
		Viewer struct {
			Login string `json:"login"`
		} `json:"viewer"`
		Repository *struct {
			PullRequests struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []prNode `json:"nodes"`
			} `json:"pullRequests"`
		} `json:"repository"`
	} `json:"data"`
}

type prNode struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updatedAt"`
	IsDraft   bool      `json:"isDraft"`
	Author    *struct {
		Login string `json:"login"`
	} `json:"author"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	ReviewRequests struct {
		Nodes []struct {
			RequestedReviewer *struct {
				Login string `json:"login"`
			} `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	Files struct {
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
		Nodes []struct {
			Path      string `json:"path"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"nodes"`
	} `json:"files"`
}

func (n prNode) toPR(viewer string, specs SpecMatcher) PullRequest {
	pr := PullRequest{
		Number: n.Number, Title: n.Title, UpdatedAt: n.UpdatedAt, Draft: n.IsDraft,
		MoreFiles: n.Files.PageInfo.HasNextPage,
	}
	if n.Author != nil {
		pr.Author = n.Author.Login
	} else {
		pr.Author = "ghost" // deleted account
	}
	for _, l := range n.Labels.Nodes {
		pr.Labels = append(pr.Labels, l.Name)
	}
	for _, r := range n.ReviewRequests.Nodes {
		if r.RequestedReviewer != nil && viewer != "" && strings.EqualFold(r.RequestedReviewer.Login, viewer) {
			pr.ReviewRequested = true
		}
	}
	for _, f := range n.Files.Nodes {
		if specs.Match(f.Path) {
			pr.Specs = append(pr.Specs, PRFile{Path: f.Path, Additions: f.Additions, Deletions: f.Deletions})
		}
	}
	return pr
}

// graphql posts a query and decodes data into out. GraphQL errors (HTTP 200
// with an errors array) are returned as errors.
func (c *Client) graphql(ctx context.Context, op string, tok Token, body []byte, out any) error {
	resp, err := c.send(ctx, op, "POST", c.graphqlURL(), tok, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var raw struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return fmt.Errorf("github: %s: decode: %w", op, err)
	}
	if len(raw.Errors) > 0 && raw.Errors[0].Type == "RATE_LIMITED" {
		return &RateLimitError{ResetAt: time.Now().Add(time.Minute)}
	}
	if len(raw.Errors) > 0 && len(raw.Data) == 0 || string(raw.Data) == "null" {
		msg := "no data"
		if len(raw.Errors) > 0 {
			msg = raw.Errors[0].Message
		}
		return fmt.Errorf("github: %s: %s", op, msg)
	}
	wrapped, _ := json.Marshal(map[string]json.RawMessage{"data": raw.Data})
	if err := json.Unmarshal(wrapped, out); err != nil {
		return fmt.Errorf("github: %s: decode data: %w", op, err)
	}
	return nil
}

// graphqlURL is api.github.com/graphql, or HOST/api/graphql on GHES.
func (c *Client) graphqlURL() string {
	if base, ok := strings.CutSuffix(c.cfg.APIURL, "/api/v3"); ok {
		return base + "/api/graphql"
	}
	return c.cfg.APIURL + "/graphql"
}

// ---------------------------------------------------------------- filters

// Filter narrows the PR list (#11).
type Filter struct {
	All      bool   // include PRs that touch no spec
	MyReview bool   // only PRs requesting the viewer's review
	Label    string // only PRs with this label
}

// Select applies f and orders the result: PRs requesting the viewer's
// review first, then by last update, newest first.
func Select(prs []PullRequest, f Filter) []PullRequest {
	var out []PullRequest
	for _, pr := range prs {
		if !f.All && len(pr.Specs) == 0 {
			continue
		}
		if f.MyReview && !pr.ReviewRequested {
			continue
		}
		if f.Label != "" && !slices.ContainsFunc(pr.Labels, func(l string) bool { return strings.EqualFold(l, f.Label) }) {
			continue
		}
		out = append(out, pr)
	}
	slices.SortStableFunc(out, func(a, b PullRequest) int {
		if a.ReviewRequested != b.ReviewRequested {
			if a.ReviewRequested {
				return -1
			}
			return 1
		}
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
	return out
}
