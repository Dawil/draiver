package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/config"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/proposal"
	"github.com/Dawil/draiver/internal/ticketlog"
	"github.com/Dawil/draiver/internal/worktree"
)

// Proposal settling (drv-072) and `new --from-proposal` (drv-073), shared by the
// CLI verbs (`draiver proposal accept|reject|withdraw`, `draiver new <ID>
// --from-proposal`) and the web UI's triage (drvweb-033), so a board click and a
// terminal command run the same checks and write the same events.

// ErrNoBase is returned when the base cannot be defaulted (the repo is on a
// detached HEAD) and none was given. The base is the merge target / sync source,
// so an attempt must record one to be landable (drvctl-021).
var ErrNoBase = errors.New("a base branch is required: the repo is on a detached HEAD so it cannot be defaulted; pass --base <branch> (the branch this attempt lands back into)")

// ResolveBase picks a new attempt's base branch: the explicit one, else the repo's
// configured default_branch (drv-011), else the repo's current branch. A path that
// is not a git working tree records no base (repo validity is a daemon-time
// concern, drvctl-017); a detached HEAD with nothing configured is ErrNoBase.
func ResolveBase(ctx context.Context, repoPath, explicit string) (string, error) {
	if b := strings.TrimSpace(explicit); b != "" {
		return b, nil
	}
	if cfg, err := config.Load(""); err == nil {
		if b := cfg.RepoSettings(repoPath).Branch; b != "" {
			return b, nil
		}
	}
	head, ok, err := worktree.HeadBranch(ctx, repoPath)
	switch {
	case err != nil:
		return "", nil
	case !ok:
		return "", ErrNoBase
	default:
		return head, nil
	}
}

// Proposals folds an investigation's proposals from its log.
func (r *Repo) Proposals(ticket, att string) ([]proposal.Proposal, error) {
	events, err := ticketlog.Read(r.root, ticket, att)
	if err != nil {
		return nil, err
	}
	return proposal.Fold(events), nil
}

// Settled is the outcome of a proposal verdict.
type Settled struct {
	ID       string            // the proposal's <codebase-id>@<n>#<k>
	Proposal proposal.Proposal // as it was before the verdict
	Event    event.Event       // the verdict event written
	// InvestigationDone reports whether the investigation is Done afterwards.
	InvestigationDone bool
}

// SettleProposal writes an accept, reject or withdraw event against an open
// proposal of the investigation (ticket, att). verb heads the body ("Accepted",
// "Rejected", "Withdrew"); reason is optional. Accept and reject are human
// verdicts, refused for an agent actor so an investigation can't settle its own
// recommendations.
func (r *Repo) SettleProposal(ticket, att string, seq int, typ, verb, reason string) (Settled, error) {
	id := proposal.ID(ticket, att, seq)
	if typ != proposal.TypeWithdraw && strings.HasPrefix(r.actor, "agent:") {
		return Settled{}, fmt.Errorf("refusing to %s proposal %s as %s: settling a proposal is a human's decision", strings.TrimPrefix(typ, "proposal-"), id, r.actor)
	}
	ps, err := r.Proposals(ticket, att)
	if err != nil {
		return Settled{}, err
	}
	p, err := proposal.Check(ps, seq, id)
	if err != nil {
		return Settled{}, err
	}
	ev := event.Event{Type: typ, Refs: []int{seq}, Body: proposal.VerdictBody(verb, id, p.Title, reason)}
	if typ == proposal.TypeWithdraw {
		ev.Supersedes = []int{seq}
	}
	written, err := r.AppendAt(ticket, att, ev)
	if err != nil {
		return Settled{}, err
	}
	return Settled{ID: id, Proposal: p, Event: written, InvestigationDone: r.investigationDone(ticket, att)}, nil
}

func (r *Repo) investigationDone(ticket, att string) bool {
	a, err := project.LoadAttempt(r.root, ticket, att)
	return err == nil && a.State == project.Done
}

// FromProposal is what NewFromProposal creates a ticket from.
type FromProposal struct {
	ID              string // the new ticket's ID, supplied by the human
	Ticket, Attempt string // the investigation (resolved: on-disk attempt id)
	Seq             int    // the proposal's seq
	Title           string // overrides the proposal's provisional title when set
	Tool, Model     string
	Base            string // explicit base; else ResolveBase
	// Optional board-grouping spec metadata.
	Project, Team, Assignee string
}

// Created is the outcome of NewFromProposal.
type Created struct {
	Ticket            string // the new ticket's ID
	Attempt           attempt.Meta
	ProposalID        string
	Proposal          proposal.Proposal // as it was before acceptance
	Accept            event.Event       // the proposal-accept event
	InvestigationDone bool
}

// NewFromProposal creates ticket f.ID from an open, non-null proposal and accepts
// the proposal as that ticket in one step (drv-073). The ID must be new and valid;
// the repo is the investigation's codebase. Every check runs before any write, and
// any failure after the ticket dir is made removes it again, so a refused or failed
// creation leaves neither an orphan ticket nor a proposal accepted without one.
func (r *Repo) NewFromProposal(ctx context.Context, f FromProposal) (Created, error) {
	id := strings.TrimSpace(f.ID)
	pid := proposal.ID(f.Ticket, f.Attempt, f.Seq)
	if strings.HasPrefix(r.actor, "agent:") {
		return Created{}, fmt.Errorf("refusing to create a ticket from proposal %s as %s: accepting a proposal is a human's decision", pid, r.actor)
	}
	if id == "" {
		return Created{}, fmt.Errorf("a ticket ID is required")
	}
	if r.root.Exists(id) {
		return Created{}, fmt.Errorf("ticket %q already exists", id)
	}
	if err := codebase.ValidateTicketID(id); err != nil {
		return Created{}, err
	}
	inv := proposal.Investigation(f.Ticket, f.Attempt)
	ps, err := r.Proposals(f.Ticket, f.Attempt)
	if err != nil {
		return Created{}, err
	}
	p, err := proposal.CheckFromProposal(ps, f.Seq, pid)
	if err != nil {
		return Created{}, fmt.Errorf("refusing --from-proposal: %w", err)
	}
	repoPath, err := r.investigationRepo(f.Ticket, f.Attempt)
	if err != nil {
		return Created{}, err
	}
	title := strings.TrimSpace(f.Title)
	if title == "" {
		title = p.Title
	}
	base, err := ResolveBase(ctx, repoPath, f.Base)
	if err != nil {
		return Created{}, err
	}

	if err := r.root.EnsureTicketDir(id); err != nil {
		return Created{}, err
	}
	rollback := func(cause error) error {
		if rmErr := os.RemoveAll(r.root.TicketDir(id)); rmErr != nil {
			return fmt.Errorf("%w (and removing the half-created ticket %s failed: %v)", cause, r.root.TicketDir(id), rmErr)
		}
		return cause
	}
	if err := os.WriteFile(r.root.SpecPath(id), proposalSpec(id, title, pid, inv, f, p.Body), 0o644); err != nil {
		return Created{}, rollback(fmt.Errorf("write spec: %w", err))
	}
	m, err := attempt.Create(r.root, id, attempt.New{
		Tool: f.Tool, Model: f.Model, Repo: repoPath, Base: base, Actor: r.actor,
	})
	if err != nil {
		return Created{}, rollback(err)
	}
	written, err := r.AppendAt(f.Ticket, f.Attempt, event.Event{
		Type:      proposal.TypeAccept,
		Refs:      []int{f.Seq},
		NewTicket: id,
		Body:      proposal.AcceptBody(pid, p.Title, id),
	})
	if err != nil {
		return Created{}, rollback(fmt.Errorf("settle proposal %s: %w", pid, err))
	}
	// Re-fold: if a concurrent verdict landed first, ours is ignored (the first
	// verdict on an open proposal wins), so this ticket must not stand.
	if ps, err = r.Proposals(f.Ticket, f.Attempt); err == nil {
		if now, ok := proposal.Find(ps, f.Seq); ok && now.SettledSeq != written.Seq {
			return Created{}, rollback(fmt.Errorf("proposal %s was settled concurrently (%s by %s in #%d); ticket %s was not created", pid, now.Status, now.SettledBy, now.SettledSeq, id))
		}
	}
	return Created{
		Ticket: id, Attempt: m, ProposalID: pid, Proposal: p, Accept: written,
		InvestigationDone: r.investigationDone(f.Ticket, f.Attempt),
	}, nil
}

// investigationRepo is the repo a ticket from one of an investigation's proposals
// targets: its codebase's registered path, else the path the investigation
// attempt itself recorded.
func (r *Repo) investigationRepo(ticket, att string) (string, error) {
	if reg, err := codebase.Load(r.root); err == nil {
		if cb, ok := reg.ByID(ticket); ok && strings.TrimSpace(cb.Path) != "" {
			return cb.Path, nil
		}
	}
	m, err := attempt.LoadMeta(r.root, ticket, att)
	if err != nil {
		return "", fmt.Errorf("read investigation %s: %w", proposal.Investigation(ticket, att), err)
	}
	if strings.TrimSpace(m.Repo) == "" {
		return "", fmt.Errorf("investigation %s records no repo, and codebase %s is not registered: can't tell which repo the ticket targets", proposal.Investigation(ticket, att), ticket)
	}
	return m.Repo, nil
}

// proposalSpec renders the spec.md of a ticket created from a proposal: identity
// and provenance frontmatter, the title as heading, a pointer back to the
// proposal, then the proposal body verbatim.
func proposalSpec(id, title, pid, inv string, f FromProposal, body string) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %s\n", id)
	b.WriteString(YAMLLine("title", title) + "\n")
	b.WriteString(YAMLLine("proposal", pid) + "\n")
	b.WriteString(YAMLLine("investigation", inv) + "\n")
	b.WriteString(OptionalSpecLine("project", f.Project, "acme-web"))
	b.WriteString(OptionalSpecLine("team", f.Team, "platform"))
	b.WriteString(OptionalSpecLine("assignee", f.Assignee, "alice"))
	fmt.Fprintf(&b, "created: %s\n", time.Now().UTC().Format(time.RFC3339))
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "> Created from proposal `%s`, raised by investigation `%s`.\n", pid, inv)
	fmt.Fprintf(&b, "> The proposal as written: `draiver recall %s %d`.\n\n", inv, f.Seq)
	if s := strings.TrimSpace(body); s != "" {
		b.WriteString(s + "\n")
	}
	return []byte(b.String())
}

// YAMLLine renders one `key: value` spec frontmatter line (no newline), quoting
// the value as YAML needs.
func YAMLLine(key, val string) string {
	out, err := yaml.Marshal(map[string]string{key: val})
	if err != nil {
		return key + ": " + val
	}
	return strings.TrimRight(string(out), "\n")
}

// OptionalSpecLine renders a spec.md metadata line (newline included): a set
// value as a real YAML line, an unset one as a commented example naming the key,
// a sample, and that it is optional board-grouping metadata.
func OptionalSpecLine(key, val, example string) string {
	if strings.TrimSpace(val) != "" {
		return YAMLLine(key, val) + "\n"
	}
	return fmt.Sprintf("# %s: %s  # optional board-grouping metadata\n", key, example)
}
