package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/proposal"
	"github.com/Dawil/draiver/internal/repo"
	"github.com/Dawil/draiver/internal/store"
)

// Investigations in the web UI (drvweb-033). The codebase show page lists a
// codebase's investigations (drv-071). Each one has a page with its framing, the
// metrics snapshot it was created from, a link to its attempt view, and its
// proposals (drv-072). A human triages each unsettled proposal there:
//
//   - Accept a non-null proposal under a ticket ID they type, which runs `draiver new
//     <ID> --from-proposal <proposal>` (drv-073) in-process (repo.NewFromProposal).
//   - Accept a null proposal ("no intervention recommended"): agree nothing needs
//     doing (repo.SettleProposal, as `draiver proposal accept`).
//   - Reject either, with an optional reason (`draiver proposal reject --reason`).
//
// Investigations are started by hand only, so the codebase page offers the
// `draiver investigation new` command to copy rather than a button.

// investigationRowVM is one row of the codebase page's investigations slot.
type investigationRowVM struct {
	Address  string // <codebase-id>@<n>
	Href     string
	Title    string
	State    project.State
	Archived bool
	Started  string
	// Proposals counts the live proposals (not withdrawn or superseded); Settled
	// how many of them a human has accepted or rejected.
	Proposals int
	Settled   int
}

// investigationsSlotVM drives the codebase page's investigations section.
type investigationsSlotVM struct {
	Codebase   string
	NewCommand string // the `draiver investigation new` command to copy
	Rows       []investigationRowVM
}

// proposalVM is one proposal on the investigation page.
type proposalVM struct {
	Seq    int
	ID     string
	Title  string
	Body   template.HTML
	Null   bool
	Status proposal.Status
	Live   bool
	Open   bool
	// SettledBy and Reason describe a verdict once there is one.
	SettledBy string
	Reason    string
	// Ticket is the ticket an accepted proposal became, with its page and state.
	Ticket      string
	TicketHref  string
	TicketState project.State
	TicketFound bool
	// AcceptAction / RejectAction are the triage forms' POST targets.
	AcceptAction string
	RejectAction string
	// Error, TicketInput and ReasonInput carry a refused triage back to its form.
	Error       string
	TicketInput string
	ReasonInput string
}

// investigationVM drives investigation.html.
type investigationVM struct {
	FaviconHref string
	Codebase    codebaseRowVM
	Address     string
	Title       string
	State       project.State
	Framing     template.HTML // the creation event's body (framing and snapshot summary)
	Snapshot    string        // the metrics-snapshot.json artefact, pretty-printed
	AttemptHref string
	ForkCommand string
	Proposals   []proposalVM
	Live        int
	Settled     int
	Flash       string // a confirmation after a successful triage
	FlashTicket string // the ticket an accept created, linked from the flash
	FlashHref   string
}

// investigationNewCommand is the command that starts an investigation on a
// codebase, with --data when the webui's root is not the CLI default.
func investigationNewCommand(cbID, dataDir string) string {
	cmd := "draiver "
	if def, err := store.DefaultDir(); dataDir != "" && (err != nil || filepath.Clean(dataDir) != filepath.Clean(def)) {
		cmd += "--data " + shellQuote(dataDir) + " "
	}
	return cmd + "investigation new " + shellQuote(cbID)
}

// copyCommandVM drives the "copy-command" partial.
type copyCommandVM struct{ Command, TestID, Label string }

func copyCommand(command, testID, label string) copyCommandVM {
	return copyCommandVM{Command: command, TestID: testID, Label: label}
}

// investigationHref is an investigation page's URL.
func investigationHref(cbID, att string) string {
	return codebaseHref(cbID) + "/investigations/" + url.PathEscape(attempt.Short(att))
}

// investigationTitle reads the framing title off the creation event's headline
// ("Investigation <addr> started: <title>"); "" when none was given.
func investigationTitle(a project.Attempt) string {
	if len(a.Events) == 0 {
		return ""
	}
	head, _, _ := strings.Cut(strings.TrimLeft(a.Events[0].Body, "\n"), "\n")
	if _, title, ok := strings.Cut(head, " started: "); ok {
		return strings.TrimSpace(title)
	}
	return ""
}

// proposalCounts returns the live proposals and how many are settled.
func proposalCounts(ps []proposal.Proposal) (live, settled int) {
	for _, p := range ps {
		if !p.Status.Live() {
			continue
		}
		live++
		if p.Status.Settled() {
			settled++
		}
	}
	return live, settled
}

// investigationsSlot lists a codebase's investigations, newest first.
func (s *Server) investigationsSlot(cbID string) investigationsSlotVM {
	vm := investigationsSlotVM{Codebase: cbID, NewCommand: investigationNewCommand(cbID, s.root.Dir)}
	if !investigation.IsContainer(s.root, cbID) {
		return vm
	}
	ids, err := s.root.ListAttempts(cbID)
	if err != nil {
		return vm
	}
	for i := len(ids) - 1; i >= 0; i-- {
		a, err := project.LoadAttempt(s.root, cbID, ids[i])
		if err != nil {
			continue
		}
		live, settled := proposalCounts(proposal.Fold(a.Events))
		row := investigationRowVM{
			Address: proposal.Investigation(cbID, a.ID), Href: investigationHref(cbID, a.ID),
			Title: investigationTitle(a), State: a.State, Archived: a.Archived,
			Proposals: live, Settled: settled,
		}
		if t := attemptStart(a); !t.IsZero() {
			row.Started = t.Local().Format("2006-01-02")
		}
		vm.Rows = append(vm.Rows, row)
	}
	return vm
}

// lookupInvestigation resolves the {id}/{n} path values to a registered codebase
// and one of its investigations. ok is false (404) when either is missing.
func (s *Server) lookupInvestigation(r *http.Request) (codebase.Codebase, string, bool, error) {
	cb, ok, err := s.lookupCodebase(r.PathValue("id"))
	if err != nil || !ok {
		return cb, "", false, err
	}
	if !investigation.IsContainer(s.root, cb.ID) {
		return cb, "", false, nil
	}
	att := attempt.Canonical(s.root, cb.ID, r.PathValue("n"))
	if att == "" || strings.ContainsAny(att, `/\.`) || !s.root.AttemptExists(cb.ID, att) {
		return cb, "", false, nil
	}
	return cb, att, true, nil
}

// triageResult carries a refused triage back onto the page, beside its proposal.
type triageResult struct {
	Seq         int
	Err         string
	TicketInput string
	ReasonInput string
}

func (s *Server) handleInvestigation(w http.ResponseWriter, r *http.Request) {
	cb, att, ok, err := s.lookupInvestigation(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	vm, err := s.investigationPage(cb, att, triageResult{})
	if err != nil {
		s.fail(w, err)
		return
	}
	// A successful triage redirects here with ?settled=<seq>; the confirmation is
	// built from the log, so the query string carries no free text.
	if seq, err := strconv.Atoi(r.URL.Query().Get("settled")); err == nil {
		for _, p := range vm.Proposals {
			if p.Seq != seq || !p.Status.Settled() {
				continue
			}
			switch {
			case p.Ticket != "":
				vm.Flash = fmt.Sprintf("Accepted proposal %s as ticket", p.ID)
				vm.FlashTicket, vm.FlashHref = p.Ticket, p.TicketHref
			default:
				vm.Flash = fmt.Sprintf("Proposal %s %s.", p.ID, p.Status)
			}
		}
	}
	s.render(w, "investigation.html", vm)
}

// investigationPage builds the page's view model; tr, when set, puts a refused
// triage's error and inputs back on its proposal's form.
func (s *Server) investigationPage(cb codebase.Codebase, att string, tr triageResult) (investigationVM, error) {
	a, err := project.LoadAttempt(s.root, cb.ID, att)
	if err != nil {
		return investigationVM{}, err
	}
	reg, byPath, err := s.loadCodebases()
	if err != nil {
		return investigationVM{}, err
	}
	if c, ok := reg.ByID(cb.ID); ok {
		cb = c
	}
	vm := investigationVM{
		FaviconHref: s.faviconHref(),
		Codebase:    codebaseRow(cb, byPath[codebase.NormalizePath(cb.Path)]),
		Address:     proposal.Investigation(cb.ID, att),
		Title:       investigationTitle(a),
		State:       a.State,
		AttemptHref: "/ticket/" + url.PathEscape(cb.ID) + "/" + url.PathEscape(att),
		ForkCommand: s.forkCommandFor(cb.ID, att),
	}
	if len(a.Events) > 0 {
		// The headline repeats the address and title already in the page header.
		_, rest, _ := strings.Cut(strings.TrimLeft(a.Events[0].Body, "\n"), "\n")
		vm.Framing = s.toHTML(rest)
	}
	vm.Snapshot = s.readSnapshot(cb.ID, att)
	base := investigationHref(cb.ID, att) + "/proposals/"
	for _, p := range proposal.Fold(a.Events) {
		pv := proposalVM{
			Seq: p.Seq, ID: proposal.ID(cb.ID, att, p.Seq), Title: p.Title, Body: s.toHTML(p.Body),
			Null: p.Null, Status: p.Status, Live: p.Status.Live(), Open: p.Status == proposal.Open,
			SettledBy: p.SettledBy, Reason: p.Reason, Ticket: p.Ticket,
			AcceptAction: base + strconv.Itoa(p.Seq) + "/accept",
			RejectAction: base + strconv.Itoa(p.Seq) + "/reject",
		}
		if p.Ticket != "" {
			pv.TicketHref = "/ticket/" + url.PathEscape(p.Ticket)
			pv.TicketState, pv.TicketFound = s.ticketState(p.Ticket)
		}
		if tr.Seq == p.Seq {
			pv.Error, pv.TicketInput, pv.ReasonInput = tr.Err, tr.TicketInput, tr.ReasonInput
		}
		vm.Proposals = append(vm.Proposals, pv)
	}
	vm.Live, vm.Settled = proposalCounts(proposal.Fold(a.Events))
	return vm, nil
}

// readSnapshot returns the creation event's metrics snapshot, pretty-printed, or
// "" when the artefact is missing.
func (s *Server) readSnapshot(ticket, att string) string {
	data, err := os.ReadFile(filepath.Join(s.root.ArtefactsDir(ticket, att), investigation.SnapshotArtefact))
	if err != nil {
		return ""
	}
	var v any
	if json.Unmarshal(data, &v) == nil {
		if out, err := json.MarshalIndent(v, "", "  "); err == nil {
			return string(out)
		}
	}
	return string(data)
}

// ticketState is the state of a ticket's newest attempt, for an accepted
// proposal's link (investigation → ticket → landed).
func (s *Server) ticketState(ticket string) (project.State, bool) {
	if codebase.ValidateTicketID(ticket) != nil || !s.root.Exists(ticket) {
		return "", false
	}
	ids, err := s.root.ListAttempts(ticket)
	if err != nil || len(ids) == 0 {
		return "", false
	}
	a, err := project.LoadAttempt(s.root, ticket, ids[len(ids)-1])
	if err != nil {
		return "", false
	}
	return a.State, true
}

// handleProposalTriage serves POST …/proposals/{seq}/accept and …/reject. A
// success redirects (303) back to the investigation page; a refusal re-renders it
// (409) with the error beside the proposal and the human's input kept, having
// written nothing.
func (s *Server) handleProposalTriage(verdict string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			http.Error(w, "draiver: cross-origin request refused", http.StatusForbidden)
			return
		}
		cb, att, ok, err := s.lookupInvestigation(r)
		if err != nil {
			s.fail(w, err)
			return
		}
		seq, serr := strconv.Atoi(r.PathValue("seq"))
		if !ok || serr != nil || seq <= 0 {
			http.NotFound(w, r)
			return
		}
		ps, err := s.gw.Proposals(cb.ID, att)
		if err != nil {
			s.fail(w, err)
			return
		}
		p, found := proposal.Find(ps, seq)
		if !found {
			http.NotFound(w, r)
			return
		}
		tr := triageResult{Seq: seq, TicketInput: strings.TrimSpace(r.FormValue("ticket_id")), ReasonInput: strings.TrimSpace(r.FormValue("reason"))}
		switch {
		case verdict == "reject":
			_, err = s.gw.SettleProposal(cb.ID, att, seq, proposal.TypeReject, "Rejected", tr.ReasonInput)
		case p.Null:
			_, err = s.gw.SettleProposal(cb.ID, att, seq, proposal.TypeAccept, "Accepted", "")
		case tr.TicketInput == "":
			err = errors.New("enter the ticket ID to create, e.g. one you just made in your forge")
		default:
			_, err = s.gw.NewFromProposal(r.Context(), repo.FromProposal{
				ID: tr.TicketInput, Ticket: cb.ID, Attempt: att, Seq: seq,
			})
			if err == nil {
				// Register the new ticket's repo as `draiver new` does; it is the
				// investigation's own codebase, so this is normally a no-op.
				_, _, _ = s.gw.SyncCodebases()
			}
		}
		if err != nil {
			tr.Err = err.Error()
			vm, verr := s.investigationPage(cb, att, tr)
			if verr != nil {
				s.fail(w, verr)
				return
			}
			var buf strings.Builder
			if terr := s.tmpl.ExecuteTemplate(&buf, "investigation.html", vm); terr != nil {
				s.fail(w, terr)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(buf.String()))
			return
		}
		http.Redirect(w, r, investigationHref(cb.ID, att)+"?settled="+strconv.Itoa(seq), http.StatusSeeOther)
	}
}
