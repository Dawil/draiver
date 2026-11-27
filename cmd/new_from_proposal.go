package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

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
// spec frontmatter names the proposal and investigation it came from. The work is
// repo.NewFromProposal, shared with the web UI's triage (drvweb-033).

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
	c, err := repo.New(root, actor).NewFromProposal(cmd.Context(), repo.FromProposal{
		ID: id, Ticket: ref.Ticket, Attempt: ref.Attempt, Seq: ref.Seq,
		Title: newTitle, Tool: newTool, Model: newModel, Base: newBase,
		Project: newProject, Team: newTeam, Assignee: newAssignee,
	})
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "created %s attempt %s at %s\n", id, c.Attempt.ID, root.TicketDir(id))
	fmt.Fprintf(out, "accepted proposal %s (#%d) as ticket %s: %s\n", c.ProposalID, c.Accept.Seq, id, c.Proposal.Title)
	if c.InvestigationDone {
		fmt.Fprintf(out, "investigation %s is Done: every proposal is settled\n", proposal.Investigation(ref.Ticket, ref.Attempt))
	}
	registerCodebase(cmd, root, c.Attempt.Repo)
	return nil
}
