package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Dawil/draiver/internal/agentmsg"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/proposal"
	"github.com/Dawil/draiver/internal/repo"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// Proposals (drv-072): an investigation's recommendations, recorded as events on
// its own log and settled by a human. Nothing is created outside the data root and
// no forge is called. See internal/proposal and docs/codebases.md.

var (
	proposeBody       string
	proposeNone       bool
	proposeSupersedes string
	proposalTarget    string
	proposalReason    string
	proposalLsJSON    bool
)

var proposeCmd = &cobra.Command{
	Use:   "propose [\"<provisional title>\"] --body <file|->",
	Short: "Record a proposal (or, with --none, that no intervention is recommended) on an investigation",
	Long: "Run inside an investigation, propose records a recommended ticket as a\n" +
		"`proposal` event on the investigation's log, under a provisional title. The\n" +
		"body (a file, or - for stdin) is free text: what to change, why (citing the\n" +
		"touches, transcripts or metrics behind it), and the targeted eval(s) expected\n" +
		"to flip from failing to passing.\n\n" +
		"--none records a null proposal: \"no intervention recommended, because …\".\n" +
		"It is settled like any other, so a finished investigation that found nothing\n" +
		"can be told apart from one that hasn't finished.\n\n" +
		"--supersedes <proposal> revises an unsettled proposal; `draiver proposal\n" +
		"withdraw` retracts one. Nothing is created outside draiver: a human settles\n" +
		"each proposal with `draiver proposal accept|reject`.\n\n" +
		"The investigation is the supervised session's, or --investigation <codebase-id@n>.",
	Args: cobra.MaximumNArgs(1),
	RunE: runPropose,
}

func runPropose(cmd *cobra.Command, args []string) error {
	title := ""
	if len(args) == 1 {
		title = strings.TrimSpace(args[0])
	}
	switch {
	case proposeNone && title != "":
		return fmt.Errorf("propose --none takes no title: a null proposal is headed %q", proposal.NullTitle)
	case !proposeNone && title == "":
		return fmt.Errorf("propose needs a provisional title (or --none for \"no intervention recommended\")")
	case strings.Contains(title, "\n"):
		return fmt.Errorf("the provisional title must be one line")
	}
	if proposeBody == "" {
		return fmt.Errorf("--body is required: a file, or - for stdin")
	}
	body, err := readBody(cmd.InOrStdin(), proposeBody)
	if err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("--body is empty: say what to change and why (or, with --none, why nothing should)")
	}
	root, err := resolveRoot()
	if err != nil {
		return err
	}
	ticket, att, err := investigationTarget(root, proposalTarget)
	if err != nil {
		return err
	}
	ev := event.Event{Type: proposal.TypeProposal}
	if proposeNone {
		title, ev.Outcome = proposal.NullTitle, proposal.OutcomeNone
	}
	ev.Body = proposal.ProposalBody(title, body)
	if proposeSupersedes != "" {
		ps, err := foldProposals(root, ticket, att)
		if err != nil {
			return err
		}
		ref, err := proposalRef(root, proposeSupersedes, ticket, att)
		if err != nil {
			return err
		}
		if ref.Ticket != ticket || ref.Attempt != att {
			return fmt.Errorf("--supersedes %s: a proposal can only revise one on its own investigation, %s", proposeSupersedes, proposal.Investigation(ticket, att))
		}
		if _, err := proposal.Check(ps, ref.Seq, proposal.ID(ticket, att, ref.Seq)); err != nil {
			return fmt.Errorf("--supersedes: %w", err)
		}
		ev.Supersedes = []int{ref.Seq}
	}
	written, _, err := appendEventAt(root, ticket, att, ev)
	if err != nil {
		return err
	}
	kind := "proposal"
	if proposeNone {
		kind = "null proposal"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "recorded %s %s: %s\n", kind, proposal.ID(ticket, att, written.Seq), title)
	return nil
}

var proposalCmd = &cobra.Command{
	Use:   "proposal",
	Short: "List and settle an investigation's proposals",
	Long: "An investigation's proposals stay inside draiver, under provisional titles,\n" +
		"until a human settles each one. Accepting is the settled state. `draiver new\n" +
		"<ID> --from-proposal <proposal>` (drv-073) accepts an open non-null proposal\n" +
		"and creates its ticket under the ID you supply, in one step. An investigation\n" +
		"is Done when it has at least one proposal and every proposal is settled.\n" +
		"A proposal is addressed <codebase-id>@<n>#<k>, as `proposal ls` prints it.",
}

var proposalLsCmd = &cobra.Command{
	Use:   "ls [<codebase-id>[@<n>]]",
	Short: "List proposals: one investigation's, a codebase's, or every investigation's",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runProposalLs,
}

var proposalAcceptCmd = &cobra.Command{
	Use:   "accept <proposal>",
	Short: "Accept a proposal (a human verb): it is settled",
	Long: "accept settles a proposal as accepted, writing a `proposal-accept` event on\n" +
		"the investigation's log, without creating a ticket. To accept a non-null\n" +
		"proposal and create its ticket in one step, use `draiver new <ID>\n" +
		"--from-proposal <proposal>` (drv-073) instead: once settled, a proposal\n" +
		"can't become a ticket. Accepting a null proposal agrees nothing needs doing.",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return settleProposal(cmd, args[0], proposal.TypeAccept, "Accepted", "")
	},
}

var proposalRejectCmd = &cobra.Command{
	Use:   "reject <proposal> [--reason …]",
	Short: "Reject a proposal (a human verb), recording why",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return settleProposal(cmd, args[0], proposal.TypeReject, "Rejected", proposalReason)
	},
}

var proposalWithdrawCmd = &cobra.Command{
	Use:   "withdraw <proposal> [--reason …]",
	Short: "Withdraw an unsettled proposal (the investigation revising its recommendations)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return settleProposal(cmd, args[0], proposal.TypeWithdraw, "Withdrew", proposalReason)
	},
}

// settleProposal writes an accept, reject or withdraw event against an open
// proposal. Accept and reject are human verdicts, refused for an agent actor so an
// investigation can't settle its own recommendations.
func settleProposal(cmd *cobra.Command, raw, typ, verb, reason string) error {
	root, err := resolveRoot()
	if err != nil {
		return err
	}
	ref, err := proposalRef(root, raw, "", "")
	if err != nil {
		return err
	}
	actor, err := resolveWriteActor()
	if err != nil {
		return err
	}
	if typ != proposal.TypeWithdraw && strings.HasPrefix(actor, "agent:") {
		return fmt.Errorf("refusing to %s proposal %s as %s: settling a proposal is a human's decision", strings.TrimPrefix(typ, "proposal-"), raw, actor)
	}
	ps, err := foldProposals(root, ref.Ticket, ref.Attempt)
	if err != nil {
		return err
	}
	id := proposal.ID(ref.Ticket, ref.Attempt, ref.Seq)
	p, err := proposal.Check(ps, ref.Seq, id)
	if err != nil {
		return err
	}
	ev := event.Event{Type: typ, Refs: []int{ref.Seq}, Body: proposal.VerdictBody(verb, id, p.Title, reason)}
	if typ == proposal.TypeWithdraw {
		ev.Supersedes = []int{ref.Seq}
	}
	written, err := repo.New(root, actor).AppendAt(ref.Ticket, ref.Attempt, ev)
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s proposal %s (#%d): %s\n", strings.ToLower(verb), id, written.Seq, p.Title)
	if typ == proposal.TypeAccept && !p.Null {
		fmt.Fprintf(cmd.OutOrStdout(), "  note: accepted without a ticket. To accept a proposal and create its ticket in one step, run `draiver new <ID> --from-proposal <proposal>` on an open proposal instead (drv-073)\n")
	}
	if a, err := project.LoadAttempt(root, ref.Ticket, ref.Attempt); err == nil && a.State == project.Done {
		fmt.Fprintf(cmd.OutOrStdout(), "investigation %s is Done: every proposal is settled\n", proposal.Investigation(ref.Ticket, ref.Attempt))
	}
	return nil
}

// lsRow is one proposal as `proposal ls --json` prints it.
type lsRow struct {
	ID            string `json:"id"`
	Investigation string `json:"investigation"`
	Title         string `json:"title"`
	Null          bool   `json:"null"`
	Status        string `json:"status"`
	SettledBy     string `json:"settled_by,omitempty"`
	Ticket        string `json:"ticket,omitempty"`
	Reason        string `json:"reason,omitempty"`
	Supersedes    []int  `json:"supersedes,omitempty"`
}

func runProposalLs(cmd *cobra.Command, args []string) error {
	root, err := resolveRoot()
	if err != nil {
		return err
	}
	targets, err := lsTargets(root, args)
	if err != nil {
		return err
	}
	rows := []lsRow{}
	out := cmd.OutOrStdout()
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, t := range targets {
		ps, err := foldProposals(root, t[0], t[1])
		if err != nil {
			return err
		}
		inv := proposal.Investigation(t[0], t[1])
		if !proposalLsJSON {
			state := ""
			if a, err := project.LoadAttempt(root, t[0], t[1]); err == nil {
				state = string(a.State)
			}
			fmt.Fprintf(tw, "%s\t%d proposal(s)\t%s\n", inv, len(ps), state)
		}
		for _, p := range ps {
			id := proposal.ID(t[0], t[1], p.Seq)
			rows = append(rows, lsRow{ID: id, Investigation: inv, Title: p.Title, Null: p.Null, Status: string(p.Status), SettledBy: p.SettledBy, Ticket: p.Ticket, Reason: p.Reason, Supersedes: p.Supersedes})
			if proposalLsJSON {
				continue
			}
			title := p.Title
			if p.Null {
				title += " (null)"
			}
			status := string(p.Status)
			if p.Ticket != "" {
				status += " → " + p.Ticket
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\n", id, status, title)
			if p.Reason != "" {
				fmt.Fprintf(tw, "  \t\treason: %s\n", oneLine(p.Reason))
			}
		}
	}
	if proposalLsJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	if len(targets) == 0 {
		fmt.Fprintln(out, "no investigations")
		return nil
	}
	return tw.Flush()
}

// lsTargets resolves `proposal ls`'s optional argument to investigation
// (ticket, attempt) pairs: one investigation, every investigation of a codebase,
// or every investigation under the root.
func lsTargets(root store.Root, args []string) ([][2]string, error) {
	var containers []string
	if len(args) == 1 {
		arg := args[0]
		if strings.Contains(arg, "@") {
			t, a, err := investigationTarget(root, arg)
			if err != nil {
				return nil, err
			}
			return [][2]string{{t, a}}, nil
		}
		if !investigation.IsContainer(root, arg) {
			return nil, fmt.Errorf("%q has no investigations: `draiver investigation new %s` starts one", arg, arg)
		}
		containers = []string{arg}
	} else {
		tickets, err := root.ListTickets()
		if err != nil {
			return nil, err
		}
		for _, t := range tickets {
			if investigation.IsContainer(root, t) {
				containers = append(containers, t)
			}
		}
	}
	var out [][2]string
	for _, c := range containers {
		ids, err := root.ListAttempts(c)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			out = append(out, [2]string{c, id})
		}
	}
	return out, nil
}

// investigationTarget resolves the investigation a proposal verb acts on: an
// explicit <codebase-id>@<n>, else the supervised session's own attempt. Either
// must be an investigation.
func investigationTarget(root store.Root, explicit string) (string, string, error) {
	arg := explicit
	if arg == "" {
		s, ok := agentmsg.FromEnv(os.Getenv)
		if !ok {
			return "", "", fmt.Errorf("no investigation: run inside an investigation's session, or pass --investigation <codebase-id@n>")
		}
		arg = s.Ticket + "@" + s.Attempt
	}
	ticket, att, err := resolveTarget(root, arg)
	if err != nil {
		return "", "", err
	}
	if !investigation.IsContainer(root, ticket) {
		return "", "", fmt.Errorf("%s is not an investigation: proposals are recorded on a codebase's investigation (`draiver investigation new`)", ticket)
	}
	return ticket, att, nil
}

// proposalRef parses a proposal address, filling a bare `#<k>` from the given
// investigation, or failing that from --investigation or the session.
func proposalRef(root store.Root, raw, ticket, att string) (proposal.Ref, error) {
	ref, err := proposal.Parse(raw)
	if err != nil {
		return proposal.Ref{}, err
	}
	if ref.Ticket == "" {
		if ticket == "" {
			if ticket, att, err = investigationTarget(root, proposalTarget); err != nil {
				return proposal.Ref{}, fmt.Errorf("proposal %q: give its full <codebase-id>@<n>#<k> address (%w)", raw, err)
			}
		}
		ref.Ticket, ref.Attempt = ticket, att
		return ref, nil
	}
	t, a, err := investigationTarget(root, ref.Ticket+"@"+ref.Attempt)
	if err != nil {
		return proposal.Ref{}, err
	}
	ref.Ticket, ref.Attempt = t, a
	return ref, nil
}

func foldProposals(root store.Root, ticket, att string) ([]proposal.Proposal, error) {
	events, err := ticketlog.Read(root, ticket, att)
	if err != nil {
		return nil, err
	}
	return proposal.Fold(events), nil
}

// readBody reads --body: a file path, or - for stdin.
func readBody(stdin io.Reader, src string) (string, error) {
	var data []byte
	var err error
	if src == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(src)
	}
	if err != nil {
		return "", fmt.Errorf("read --body: %w", err)
	}
	return string(data), nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func init() {
	pf := proposeCmd.Flags()
	pf.StringVar(&proposeBody, "body", "", "the proposal's free text: a file, or - for stdin (required)")
	pf.BoolVar(&proposeNone, "none", false, "record a null proposal: no intervention recommended (the body says why)")
	pf.StringVar(&proposeSupersedes, "supersedes", "", "an unsettled proposal (<codebase-id>@<n>#<k> or #<k>) this one revises")
	pf.StringVar(&proposalTarget, "investigation", "", "the investigation, <codebase-id>@<n> (default: this session's)")
	rootCmd.AddCommand(proposeCmd)

	proposalLsCmd.Flags().BoolVar(&proposalLsJSON, "json", false, "print the proposals as JSON")
	proposalRejectCmd.Flags().StringVar(&proposalReason, "reason", "", "why the proposal is rejected (recorded and shown by `proposal ls`)")
	proposalWithdrawCmd.Flags().StringVar(&proposalReason, "reason", "", "why the proposal is withdrawn")
	proposalWithdrawCmd.Flags().StringVar(&proposalTarget, "investigation", "", "the investigation, for a bare #<k> (default: this session's)")
	proposalCmd.AddCommand(proposalLsCmd, proposalAcceptCmd, proposalRejectCmd, proposalWithdrawCmd)
	rootCmd.AddCommand(proposalCmd)
}
