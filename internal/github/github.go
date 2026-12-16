// Package github is a thin read-only client for a repository's recent commits.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Commit is the subset of a commit this app summarizes.
type Commit struct {
	SHA, Message, Author, Date, URL string
}

// Client calls the GitHub REST API. Token is optional: a public repo reads
// without one, at GitHub's 60-requests/hour anonymous limit per egress IP.
type Client struct {
	BaseURL string // empty means https://api.github.com
	Token   string
	HTTP    *http.Client
}

// Recent returns the newest n commits on the repo's default branch. repo is
// "owner/name".
func (c Client) Recent(ctx context.Context, repo string, n int) ([]Commit, error) {
	base := c.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	u := fmt.Sprintf("%s/repos/%s/commits?per_page=%d", strings.TrimSuffix(base, "/"), repo, n)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("github: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: GET commits: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("github: %s returned %d: %s (check the team's githubRepo, or set KA_GITHUB_TOKEN if rate-limited)",
			repo, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out []struct {
		SHA     string `json:"sha"`
		HTMLURL string `json:"html_url"`
		Commit  struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
				Date string `json:"date"`
			} `json:"author"`
		} `json:"commit"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("github: decode commits: %w", err)
	}
	cs := make([]Commit, len(out))
	for i, o := range out {
		cs[i] = Commit{SHA: o.SHA[:min(7, len(o.SHA))], Message: o.Commit.Message, Author: o.Commit.Author.Name, Date: o.Commit.Author.Date, URL: o.HTMLURL}
	}
	return cs, nil
}
