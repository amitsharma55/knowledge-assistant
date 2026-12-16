package rag

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/example/knowledge-assistant/internal/team"
)

// Vuln is one open vulnerable item (ServiceNow), as summarized for the user.
type Vuln struct {
	Number, ShortDescription, State, Risk, CVSS, CVE, Asset, Component, FixedIn, Scanner, OpenedOn, DueOn, URL string
}

// VulnSource fetches a team's open vulnerable items. Team comes from scope.
type VulnSource interface {
	OpenVulns(ctx context.Context, t team.Team, limit int) ([]Vuln, error)
}

// Commit is one recent commit on a team's repository.
type Commit struct {
	SHA, Message, Author, Date, URL string
}

// CommitSource fetches a team's repository's recent commits. Team comes from scope.
type CommitSource interface {
	Recent(ctx context.Context, t team.Team, n int) ([]Commit, error)
}

// The fetch limits are fixed: a team's open vulns fit in one prompt, and the
// LLM filters (critical / overdue / one VIT) from the whole set, so a question
// like "which are overdue" is never answered from a truncated page.
const (
	vulnLimit   = 50
	commitLimit = 10
)

var (
	vulnRe = regexp.MustCompile(`(?i)\bvuln|\bcves?\b|\bcve-\d|\bvit\d`)
	// "repo" alone is the GitLab-link question, which the docs answer; it only
	// reads as a commit question with a change word next to it.
	commitRe = regexp.MustCompile(`(?i)\bcommit|\bgithub\b|\b(change[sd]?|latest|last|recent)\b.*\brepo|\brepo\w*\b.*\b(change[sd]?|latest|recent)\b`)
)

func isVulnQuery(msg string) bool   { return vulnRe.MatchString(msg) }
func isCommitQuery(msg string) bool { return commitRe.MatchString(msg) }

const vulnSystemPrompt = `You are a knowledge assistant. The user asked about their team's open security vulnerabilities. The team's live open vulnerable items from ServiceNow are given below as data — this is the only source; no documents were searched. Today is %s.

Answer the user's question from these items only:
- Lead with one sentence that answers the question (e.g. how many match, and the most pressing one).
- Then one markdown bullet per relevant item: its number as a link to its URL, the CVE, risk rating, affected asset, state, due date, and the fixed-in version.
- An item whose due date is before today is overdue (SLA breached) — say so. Due within 7 days is "due soon".
- If the user asks how to fix one, give the vulnerable component and the fixed-in version from the record; do not invent other steps.
- Reproduce numbers, CVEs, ratings and dates exactly. Never invent an item or a field. If an item the user names is not listed, say it is not among the team's open vulnerabilities.`

const commitSystemPrompt = `You are a knowledge assistant. The user asked about recent changes to their team's repository. The latest commits from GitHub are given below as data, newest first — this is the only source; no documents were searched.

Answer the user's question from these commits only:
- Lead with one sentence (e.g. the latest change, who made it and when).
- Then one markdown bullet per relevant commit: the short SHA as a link to its URL, the commit subject, author, and date. Add a few words of the commit body when it explains why.
- Long commit bodies are cut short; never mention that. Never invent a commit, author or date.`

// BuildVulnPrompt returns the model input for answering from open vulns.
func BuildVulnPrompt(question string, history []Turn, vs []Vuln, today time.Time) Prompt {
	var b strings.Builder
	b.WriteString("<vulnerabilities>\n")
	for i, v := range vs {
		fmt.Fprintf(&b, "[%d] number=%s cve=%s risk=%q cvss=%s state=%q asset=%q component=%q fixed_in=%q scanner=%q opened=%q due=%q url=%s\n%s\n---\n",
			i+1, v.Number, v.CVE, v.Risk, v.CVSS, v.State, v.Asset, v.Component, v.FixedIn, v.Scanner, day(v.OpenedOn), day(v.DueOn), v.URL, v.ShortDescription)
	}
	b.WriteString("</vulnerabilities>\n\n")
	fmt.Fprintf(&b, "Question: %s", question)
	return Prompt{System: fmt.Sprintf(vulnSystemPrompt, today.Format("2006-01-02")), History: history, User: b.String()}
}

// day trims a ServiceNow datetime to its date: the SLA reads at day
// granularity, and the time of day just clutters the answer.
func day(s string) string { return s[:min(10, len(s))] }

// BuildCommitPrompt returns the model input for answering from recent commits.
func BuildCommitPrompt(question string, history []Turn, cs []Commit) Prompt {
	var b strings.Builder
	b.WriteString("<commits>\n")
	for i, c := range cs {
		fmt.Fprintf(&b, "[%d] sha=%s author=%q date=%s url=%s\n%s\n---\n", i+1, c.SHA, c.Author, c.Date, c.URL, snippet(c.Message, 600))
	}
	b.WriteString("</commits>\n\n")
	fmt.Fprintf(&b, "Question: %s", question)
	return Prompt{System: commitSystemPrompt, History: history, User: b.String()}
}

// answerLive is the shared shape of a live-system branch: no retrieval (the
// context panel is explicitly empty), fetch, then an honest status on
// not-configured / unreachable / empty, else an LLM answer grounded only in
// the fetched rows. It never falls back to documents. fetch returns the prompt
// and how many rows it was built from.
func (o *Orchestrator) answerLive(ctx context.Context, scope Scope, out chan<- StreamEvent, what, system string, fetch func() (Prompt, int, error)) error {
	out <- StreamEvent{Type: "retrieval", Data: []RetrievedChunk{}}
	out <- StreamEvent{Type: "citation", Data: []Chunk{}}
	slug := scope.Team().Slug()
	p, n, err := fetch()
	switch {
	case errors.Is(err, ErrTeamNotConfigured):
		o.streamStatus(out, "Looking up "+what+" isn't configured for "+slug+".")
	case err != nil:
		o.logger().Warn(what+" lookup failed", "err", err, "team", slug)
		o.streamStatus(out, "Can't reach "+system+" right now — try again in a moment.")
	case n == 0:
		o.streamStatus(out, "No "+what+" found for "+slug+".")
	default:
		o.tracePrompt(p)
		if err := o.LLM.Stream(ctx, p, out); err != nil {
			return fmt.Errorf("llm: %w", err)
		}
	}
	out <- StreamEvent{Type: "done"}
	return nil
}

func (o *Orchestrator) answerVulns(ctx context.Context, question string, history []Turn, scope Scope, out chan<- StreamEvent) error {
	return o.answerLive(ctx, scope, out, "open vulnerabilities", "ServiceNow", func() (Prompt, int, error) {
		vs, err := o.Vulns.OpenVulns(ctx, scope.Team(), vulnLimit)
		return BuildVulnPrompt(question, history, vs, time.Now()), len(vs), err
	})
}

func (o *Orchestrator) answerCommits(ctx context.Context, question string, history []Turn, scope Scope, out chan<- StreamEvent) error {
	return o.answerLive(ctx, scope, out, "recent commits", "GitHub", func() (Prompt, int, error) {
		cs, err := o.Commits.Recent(ctx, scope.Team(), commitLimit)
		return BuildCommitPrompt(question, history, cs), len(cs), err
	})
}
