// Package proposal folds an investigation's proposals (drv-072) out of its log.
//
// An investigation's deliverable is a set of recommended tickets. They never leave
// draiver on their own: each is a `proposal` event on the investigation's own
// hash-chained log, with a provisional title (the event's first line), until a
// human settles it. The whole lifecycle is four event types:
//
//   - `proposal` (the agent, `draiver propose`): first line is the provisional
//     title, the rest is free text. A null proposal ("no intervention
//     recommended, because …", `propose --none`) is the same type with
//     Outcome "none". A proposal that revises an earlier one carries
//     `supersedes: [old seq]`.
//   - `proposal-accept` / `proposal-reject` (a human): `refs: [seq]`. A
//     rejection's reason is its body after the headline.
//   - `proposal-withdraw` (the agent): `refs` and `supersedes: [seq]`.
//
// A proposal's ID is `<codebase-id>@<n>#<seq>`: the seq of its `proposal` event,
// draiver-assigned and stable, and directly readable with `draiver recall`.
//
// Accepting is itself the settled state. Turning an accepted non-null proposal into
// a real ticket is `draiver new <ID> --from-proposal <proposal>` (drv-073), which is
// not needed to settle it.
package proposal

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/event"
)

// Event types.
const (
	TypeProposal = "proposal"
	TypeAccept   = "proposal-accept"
	TypeReject   = "proposal-reject"
	TypeWithdraw = "proposal-withdraw"
)

// OutcomeNone marks a null proposal.
const OutcomeNone = "none"

// NullTitle is a null proposal's headline.
const NullTitle = "No intervention recommended"

// Status is where a proposal is in its lifecycle.
type Status string

const (
	Open       Status = "open"       // awaiting a human
	Accepted   Status = "accepted"   // settled
	Rejected   Status = "rejected"   // settled
	Withdrawn  Status = "withdrawn"  // retired by the agent before settling
	Superseded Status = "superseded" // replaced by a later proposal before settling
)

// Settled reports whether the status is a human's verdict.
func (s Status) Settled() bool { return s == Accepted || s == Rejected }

// Live reports whether the proposal still counts toward the investigation (it was
// not withdrawn or superseded).
func (s Status) Live() bool { return s != Withdrawn && s != Superseded }

// Proposal is one proposal as folded from the log.
type Proposal struct {
	Seq   int
	Title string // provisional title (the event's first line)
	Body  string // the free text beneath the title
	Null  bool
	Actor string

	Status Status
	// SettledSeq / SettledBy name the accept, reject, withdraw or superseding
	// event and its actor, once there is one.
	SettledSeq int
	SettledBy  string
	// Reason is a rejection's or withdrawal's reason, when one was given.
	Reason string
	// Supersedes lists the earlier proposals this one revises.
	Supersedes []int
}

// Fold returns every proposal on an investigation's log in seq order, with its
// current status. events must be in seq order.
func Fold(events []event.Event) []Proposal {
	idx := map[int]int{}
	var out []Proposal
	for _, e := range events {
		switch e.Type {
		case TypeProposal:
			title, body := split(e.Body)
			p := Proposal{Seq: e.Seq, Title: title, Body: body, Null: e.Outcome == OutcomeNone, Actor: e.Actor, Status: Open, Supersedes: e.Supersedes}
			for _, s := range e.Supersedes {
				if i, ok := idx[s]; ok && out[i].Status == Open {
					out[i].Status, out[i].SettledSeq, out[i].SettledBy = Superseded, e.Seq, e.Actor
				}
			}
			idx[e.Seq] = len(out)
			out = append(out, p)
		case TypeAccept, TypeReject, TypeWithdraw:
			for _, r := range e.Refs {
				i, ok := idx[r]
				if !ok || out[i].Status != Open {
					continue // the first verdict on an open proposal wins
				}
				out[i].SettledSeq, out[i].SettledBy = e.Seq, e.Actor
				switch e.Type {
				case TypeAccept:
					out[i].Status = Accepted
				case TypeReject:
					out[i].Status = Rejected
					_, out[i].Reason = split(e.Body)
				case TypeWithdraw:
					out[i].Status = Withdrawn
					_, out[i].Reason = split(e.Body)
				}
			}
		}
	}
	return out
}

// Done is the investigation done rule: at least one live proposal, and every live
// proposal settled. A withdrawn or superseded proposal doesn't count either way.
func Done(events []event.Event) bool {
	live := 0
	for _, p := range Fold(events) {
		if !p.Status.Live() {
			continue
		}
		if !p.Status.Settled() {
			return false
		}
		live++
	}
	return live > 0
}

// Find returns the proposal with the given seq.
func Find(ps []Proposal, seq int) (Proposal, bool) {
	for _, p := range ps {
		if p.Seq == seq {
			return p, true
		}
	}
	return Proposal{}, false
}

// ID is a proposal's address: `<codebase-id>@<n>#<seq>`.
func ID(ticket, att string, seq int) string {
	return fmt.Sprintf("%s#%d", Investigation(ticket, att), seq)
}

// Investigation is an investigation's address: `<codebase-id>@<n>`.
func Investigation(ticket, att string) string {
	return ticket + "@" + attempt.Short(att)
}

// Ref is a parsed proposal address. Ticket and Attempt may be empty when only
// `#<seq>` (or a bare seq) was given, for the caller to fill from context.
type Ref struct {
	Ticket, Attempt string
	Seq             int
}

// Parse reads a proposal address: `<codebase-id>@<n>#<seq>`, `#<seq>` or `<seq>`.
func Parse(s string) (Ref, error) {
	s = strings.TrimSpace(s)
	target, num := "", s
	if i := strings.LastIndexByte(s, '#'); i >= 0 {
		target, num = s[:i], s[i+1:]
	}
	seq, err := strconv.Atoi(num)
	if err != nil || seq <= 0 {
		return Ref{}, fmt.Errorf("proposal %q: want <codebase-id>@<n>#<k> (as printed by `draiver proposal ls`)", s)
	}
	r := Ref{Seq: seq}
	if target != "" {
		t, a, ok := strings.Cut(target, "@")
		if !ok || t == "" || a == "" {
			return Ref{}, fmt.Errorf("proposal %q: want <codebase-id>@<n>#<k> (as printed by `draiver proposal ls`)", s)
		}
		r.Ticket, r.Attempt = t, a
	}
	return r, nil
}

// split separates a body's headline (first non-empty line) from the rest.
func split(body string) (string, string) {
	body = strings.TrimLeft(body, "\n")
	head, rest, _ := strings.Cut(body, "\n")
	return strings.TrimSpace(head), strings.TrimSpace(rest)
}

// ProposalBody renders a `proposal` event body.
func ProposalBody(title, body string) string {
	return strings.TrimSpace(title) + "\n\n" + strings.TrimSpace(body) + "\n"
}

// VerdictBody renders an accept/reject/withdraw body: a self-contained headline,
// then the optional reason.
func VerdictBody(verb, id, title, reason string) string {
	s := fmt.Sprintf("%s proposal %s: %s", verb, id, title)
	if r := strings.TrimSpace(reason); r != "" {
		s += "\n\n" + r
	}
	return s + "\n"
}

// Check reports why a proposal can't take a verdict or a revision now: it must
// exist and still be open.
func Check(ps []Proposal, seq int, id string) (Proposal, error) {
	p, ok := Find(ps, seq)
	if !ok {
		return Proposal{}, fmt.Errorf("no proposal %s: `draiver proposal ls` lists them", id)
	}
	if p.Status != Open {
		return p, fmt.Errorf("proposal %s is already %s (by %s in #%d)", id, p.Status, p.SettledBy, p.SettledSeq)
	}
	return p, nil
}
