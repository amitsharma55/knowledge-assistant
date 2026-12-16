package main

import (
	"context"

	"github.com/example/knowledge-assistant/internal/github"
	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/servicenow"
	"github.com/example/knowledge-assistant/internal/team"
)

// snClient is the slice of *servicenow.Client the adapter needs, named so tests
// can stub it.
type snClient interface {
	LatestOpen(ctx context.Context, group string, limit int) ([]servicenow.Incident, error)
	CountOpenedSince(ctx context.Context, group, windowKey string, days int) (int, error)
	Create(ctx context.Context, group, shortDescription, priority, caller string) (servicenow.Incident, error)
}

// ticketSource adapts a ServiceNow client to rag.TicketSource: it resolves the
// team's assignment group from the registry and maps incidents to rag.Ticket.
// This is the only place servicenow and team config meet rag.
type ticketSource struct {
	reg *team.Registry
	cli snClient
}

func (s ticketSource) LatestOpen(ctx context.Context, t team.Team, limit int) ([]rag.Ticket, error) {
	group := s.reg.Info(t).ServiceNowGroup
	if group == "" {
		return nil, rag.ErrTeamNotConfigured
	}
	incs, err := s.cli.LatestOpen(ctx, group, limit)
	if err != nil {
		return nil, err
	}
	out := make([]rag.Ticket, len(incs))
	for i, in := range incs {
		out[i] = rag.Ticket{
			Number:           in.Number,
			ShortDescription: in.ShortDescription,
			State:            in.State,
			Priority:         in.Priority,
			UpdatedOn:        in.UpdatedOn,
			OpenedOn:         in.OpenedOn,
			URL:              in.URL,
		}
	}
	return out, nil
}

func (s ticketSource) CountOpened(ctx context.Context, t team.Team, w rag.CountWindow) (int, error) {
	group := s.reg.Info(t).ServiceNowGroup
	if group == "" {
		return 0, rag.ErrTeamNotConfigured
	}
	return s.cli.CountOpenedSince(ctx, group, w.Key, w.Days)
}

func (s ticketSource) Create(ctx context.Context, t team.Team, d rag.TicketDraft) (rag.Ticket, error) {
	group := s.reg.Info(t).ServiceNowGroup
	if group == "" {
		return rag.Ticket{}, rag.ErrTeamNotConfigured
	}
	// Caller is left empty for now: the dev identity is an email, not a
	// resolvable sys_user. Wiring a resolvable caller is a later refinement.
	inc, err := s.cli.Create(ctx, group, d.ShortDescription, d.Priority, "")
	if err != nil {
		return rag.Ticket{}, err
	}
	return rag.Ticket{
		Number:           inc.Number,
		ShortDescription: inc.ShortDescription,
		State:            inc.State,
		Priority:         inc.Priority,
		UpdatedOn:        inc.UpdatedOn,
		OpenedOn:         inc.OpenedOn,
		URL:              inc.URL,
	}, nil
}

// vulnSource adapts the ServiceNow client to rag.VulnSource, scoped by the
// team's assignment group like tickets.
type vulnSource struct {
	reg *team.Registry
	cli interface {
		OpenVulns(ctx context.Context, group string, limit int) ([]servicenow.Vuln, error)
	}
}

func (s vulnSource) OpenVulns(ctx context.Context, t team.Team, limit int) ([]rag.Vuln, error) {
	group := s.reg.Info(t).ServiceNowGroup
	if group == "" {
		return nil, rag.ErrTeamNotConfigured
	}
	vs, err := s.cli.OpenVulns(ctx, group, limit)
	out := make([]rag.Vuln, len(vs))
	for i, v := range vs {
		out[i] = rag.Vuln(v)
	}
	return out, err
}

// commitSource adapts the GitHub client to rag.CommitSource via the team's
// githubRepo.
type commitSource struct {
	reg *team.Registry
	cli interface {
		Recent(ctx context.Context, repo string, n int) ([]github.Commit, error)
	}
}

func (s commitSource) Recent(ctx context.Context, t team.Team, n int) ([]rag.Commit, error) {
	repo := s.reg.Info(t).GitHubRepo
	if repo == "" {
		return nil, rag.ErrTeamNotConfigured
	}
	cs, err := s.cli.Recent(ctx, repo, n)
	out := make([]rag.Commit, len(cs))
	for i, c := range cs {
		out[i] = rag.Commit(c)
	}
	return out, err
}
