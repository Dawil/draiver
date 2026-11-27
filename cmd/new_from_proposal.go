package cmd

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/proposal"
	"github.com/Dawil/draiver/internal/repo"
	"github.com/Dawil/draiver/internal/store"
)

// `draiver new <ID> --from-proposal <proposal>` (drv-073): an open proposal becomes
// a real ticket under the ID a human supplies — typically one they have just made
// in their own forge. draiver never invents or creates forge IDs and calls no
// forge. Creating the ticket and accepting the proposal are one operation: the
// proposal's `proposal-accept` event carries `new_ticket: <ID>`, and the ticket's
// spec frontmatter names the proposal and investigation it came from.

var newFromProposal string

func runNewFromProposal(cmd *cobra.Command, root store.Root, id, ticketType string) error {
	switch {
	case ticketType != project.TypeTicket:
		return fmt.Errorf("--from-proposal creates an ordinary ticket; it can't be combined with --type %s", ticketType)
	case newSpecFile != "":
		return fmt.Errorf("--from-proposal seeds the spec from the proposal; it can't be combined with --spec")
	case strings.TrimSpace(newRepo) != "":
		return fmt.Errorf("--from-proposal takes the repo from the investigation's codebase; it can't be combined with --repo")
	}
	actor, err := resolveWriteActor()
	if err != nil {
		return err
	}
	if strings.HasPrefix(actor, "agent:") {
		return fmt.Errorf("refusing to create a ticket from proposal %s as %s: accepting a proposal is a human's decision", newFromProposal, actor)
	}
	ref, err := proposalRef(root, newFromProposal, "", "")
	if err != nil {
		return err
	}
	pid := proposal.ID(ref.Ticket, ref.Attempt, ref.Seq)
	inv := proposal.Investigation(ref.Ticket, ref.Attempt)
	ps, err := foldProposals(root, ref.Ticket, ref.Attempt)
	if err != nil {
		return err
	}
	p, err := proposal.CheckFromProposal(ps, ref.Seq, pid)
	if err != nil {
		return fmt.Errorf("refusing --from-proposal: %w", err)
	}
	repoPath, err := investigationRepo(root, ref.Ticket, ref.Attempt)
	if err != nil {
		return err
	}
	title := strings.TrimSpace(newTitle)
	if title == "" {
		title = p.Title
	}
	base, err := resolveBase(cmd.Context(), repoPath, newBase)
	if err != nil {
		return err
	}

	// Every check has passed: create the ticket, then settle the proposal. Any
	// failure from here removes the brand-new ticket dir, so a refused or failed
	// creation leaves neither an orphan ticket nor an accepted proposal without one.
	if err := root.EnsureTicketDir(id); err != nil {
		return err
	}
	rollback := func(cause error) error {
		if rmErr := os.RemoveAll(root.TicketDir(id)); rmErr != nil {
			return fmt.Errorf("%w (and removing the half-created ticket %s failed: %v)", cause, root.TicketDir(id), rmErr)
		}
		return cause
	}
	if err := os.WriteFile(root.SpecPath(id), proposalSpec(id, title, pid, inv, ref.Seq, p.Body), 0o644); err != nil {
		return rollback(fmt.Errorf("write spec: %w", err))
	}
	m, err := attempt.Create(root, id, attempt.New{
		Tool: newTool, Model: newModel, Repo: repoPath, Base: base, Actor: actor,
	})
	if err != nil {
		return rollback(err)
	}
	written, err := repo.New(root, actor).AppendAt(ref.Ticket, ref.Attempt, event.Event{
		Type:      proposal.TypeAccept,
		Refs:      []int{ref.Seq},
		NewTicket: id,
		Body:      proposal.AcceptBody(pid, p.Title, id),
	})
	if err != nil {
		return rollback(fmt.Errorf("settle proposal %s: %w", pid, err))
	}
	// Re-fold: if a concurrent verdict landed first, ours is ignored (the first
	// verdict on an open proposal wins), so this ticket must not stand.
	if ps, err = foldProposals(root, ref.Ticket, ref.Attempt); err == nil {
		if now, ok := proposal.Find(ps, ref.Seq); ok && now.SettledSeq != written.Seq {
			return rollback(fmt.Errorf("proposal %s was settled concurrently (%s by %s in #%d); ticket %s was not created", pid, now.Status, now.SettledBy, now.SettledSeq, id))
		}
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "created %s attempt %s at %s\n", id, m.ID, root.TicketDir(id))
	fmt.Fprintf(out, "accepted proposal %s (#%d) as ticket %s: %s\n", pid, written.Seq, id, p.Title)
	if a, err := project.LoadAttempt(root, ref.Ticket, ref.Attempt); err == nil && a.State == project.Done {
		fmt.Fprintf(out, "investigation %s is Done: every proposal is settled\n", inv)
	}
	registerCodebase(cmd, root, m.Repo)
	return nil
}

// investigationRepo is the repo a ticket from one of an investigation's proposals
// targets: its codebase's registered path, else the path the investigation
// attempt itself recorded.
func investigationRepo(root store.Root, ticket, att string) (string, error) {
	if reg, err := codebase.Load(root); err == nil {
		if cb, ok := reg.ByID(ticket); ok && strings.TrimSpace(cb.Path) != "" {
			return cb.Path, nil
		}
	}
	m, err := attempt.LoadMeta(root, ticket, att)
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
func proposalSpec(id, title, pid, inv string, seq int, body string) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %s\n", id)
	b.WriteString(yamlLine("title", title) + "\n")
	b.WriteString(yamlLine("proposal", pid) + "\n")
	b.WriteString(yamlLine("investigation", inv) + "\n")
	b.WriteString(optionalSpecLine("project", newProject, "acme-web"))
	b.WriteString(optionalSpecLine("team", newTeam, "platform"))
	b.WriteString(optionalSpecLine("assignee", newAssignee, "alice"))
	fmt.Fprintf(&b, "created: %s\n", time.Now().UTC().Format(time.RFC3339))
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "> Created from proposal `%s`, raised by investigation `%s`.\n", pid, inv)
	fmt.Fprintf(&b, "> The proposal as written: `draiver recall %s %d`.\n\n", inv, seq)
	if s := strings.TrimSpace(body); s != "" {
		b.WriteString(s + "\n")
	}
	return []byte(b.String())
}
