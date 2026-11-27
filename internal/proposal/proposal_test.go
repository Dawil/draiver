package proposal_test

import (
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/proposal"
)

func ev(seq int, typ string, opts ...func(*event.Event)) event.Event {
	e := event.Event{Seq: seq, Type: typ, Actor: "agent:x"}
	for _, o := range opts {
		o(&e)
	}
	return e
}

func body(s string) func(*event.Event)       { return func(e *event.Event) { e.Body = s } }
func refs(r ...int) func(*event.Event)       { return func(e *event.Event) { e.Refs = r } }
func supersedes(r ...int) func(*event.Event) { return func(e *event.Event) { e.Supersedes = r } }
func null(e *event.Event)                    { e.Outcome = proposal.OutcomeNone }

func TestDoneRule(t *testing.T) {
	created := ev(1, "created")
	p2 := ev(2, proposal.TypeProposal, body(proposal.ProposalBody("Add an AGENTS.md line", "why")))
	p3 := ev(3, proposal.TypeProposal, body(proposal.ProposalBody("Clearer error", "why")))
	acc2 := ev(4, proposal.TypeAccept, refs(2))
	rej3 := ev(5, proposal.TypeReject, refs(3), body(proposal.VerdictBody("Rejected", "cb@1#3", "Clearer error", "already covered")))
	nul := ev(2, proposal.TypeProposal, null, body(proposal.ProposalBody(proposal.NullTitle, "nothing repeats")))

	cases := []struct {
		name string
		evs  []event.Event
		want bool
	}{
		{"no proposals", []event.Event{created}, false},
		{"one unsettled", []event.Event{created, p2}, false},
		{"some unsettled", []event.Event{created, p2, p3, acc2}, false},
		{"all settled", []event.Event{created, p2, p3, acc2, rej3}, true},
		{"only a settled null", []event.Event{created, nul, ev(3, proposal.TypeAccept, refs(2))}, true},
		{"only an unsettled null", []event.Event{created, nul}, false},
		{"all withdrawn", []event.Event{created, p2, ev(3, proposal.TypeWithdraw, refs(2), supersedes(2))}, false},
		{"withdrawn + settled", []event.Event{created, p2, p3, ev(4, proposal.TypeWithdraw, refs(3), supersedes(3)), ev(5, proposal.TypeAccept, refs(2))}, true},
		{"superseded needs the revision settled", []event.Event{created, p2, ev(3, proposal.TypeProposal, supersedes(2), body("v2\n\nb"))}, false},
		{"stray done is not a proposal", []event.Event{created, ev(2, "done")}, false},
	}
	for _, c := range cases {
		if got := proposal.Done(c.evs); got != c.want {
			t.Errorf("%s: Done = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFoldStatusesAndReasons(t *testing.T) {
	evs := []event.Event{
		ev(2, proposal.TypeProposal, body(proposal.ProposalBody("A", "body a"))),
		ev(3, proposal.TypeProposal, body(proposal.ProposalBody("B", "body b"))),
		ev(4, proposal.TypeReject, refs(3), body(proposal.VerdictBody("Rejected", "cb@1#3", "B", "not worth it\nsecond line"))),
		ev(5, proposal.TypeAccept, refs(3)), // too late: the first verdict wins
		ev(6, proposal.TypeProposal, supersedes(2), body(proposal.ProposalBody("A v2", "better"))),
		ev(7, proposal.TypeProposal, null, body(proposal.ProposalBody(proposal.NullTitle, "x"))),
	}
	ps := proposal.Fold(evs)
	if len(ps) != 4 {
		t.Fatalf("got %d proposals, want 4", len(ps))
	}
	want := map[int]proposal.Status{2: proposal.Superseded, 3: proposal.Rejected, 6: proposal.Open, 7: proposal.Open}
	for _, p := range ps {
		if p.Status != want[p.Seq] {
			t.Errorf("#%d status %s, want %s", p.Seq, p.Status, want[p.Seq])
		}
	}
	b, _ := proposal.Find(ps, 3)
	if b.Reason != "not worth it\nsecond line" || b.Title != "B" || b.Body != "body b" {
		t.Errorf("rejected proposal = %+v", b)
	}
	n, _ := proposal.Find(ps, 7)
	if !n.Null || n.Title != proposal.NullTitle {
		t.Errorf("null proposal = %+v", n)
	}
	if _, err := proposal.Check(ps, 3, "cb@1#3"); err == nil {
		t.Error("Check on a rejected proposal should refuse")
	}
	if _, err := proposal.Check(ps, 99, "cb@1#99"); err == nil {
		t.Error("Check on a missing proposal should refuse")
	}
}

func TestIDRoundTrip(t *testing.T) {
	id := proposal.ID("cb-app", "0001", 5)
	if id != "cb-app@1#5" {
		t.Fatalf("ID = %q", id)
	}
	r, err := proposal.Parse(id)
	if err != nil || r.Ticket != "cb-app" || r.Attempt != "1" || r.Seq != 5 {
		t.Fatalf("Parse(%q) = %+v, %v", id, r, err)
	}
	if r, err := proposal.Parse("#7"); err != nil || r.Ticket != "" || r.Seq != 7 {
		t.Fatalf("Parse(#7) = %+v, %v", r, err)
	}
	for _, bad := range []string{"", "cb@1#x", "cb#3", "#0", "@1#2"} {
		if _, err := proposal.Parse(bad); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

// drv-073: an accept carrying new_ticket records the ticket; only an open,
// non-null proposal may become a ticket.
func TestFromProposal(t *testing.T) {
	newTicket := func(id string) func(*event.Event) { return func(e *event.Event) { e.NewTicket = id } }
	evs := []event.Event{
		ev(1, "created"),
		ev(2, proposal.TypeProposal, body(proposal.ProposalBody("Ticketed", "b"))),
		ev(3, proposal.TypeProposal, body(proposal.ProposalBody("Bare accept", "b"))),
		ev(4, proposal.TypeProposal, body(proposal.ProposalBody("Rejected", "b"))),
		ev(5, proposal.TypeProposal, null, body(proposal.ProposalBody(proposal.NullTitle, "b"))),
		ev(6, proposal.TypeProposal, body(proposal.ProposalBody("Open", "b"))),
		ev(7, proposal.TypeAccept, refs(2), newTicket("FORGE-1")),
		ev(8, proposal.TypeAccept, refs(3)),
		ev(9, proposal.TypeReject, refs(4)),
		// A later accept naming another ticket loses: the first verdict wins.
		ev(10, proposal.TypeAccept, refs(2), newTicket("FORGE-2")),
	}
	ps := proposal.Fold(evs)
	if p, _ := proposal.Find(ps, 2); p.Status != proposal.Accepted || p.Ticket != "FORGE-1" || p.SettledSeq != 7 {
		t.Fatalf("#2 = %+v, want accepted as FORGE-1 in #7", p)
	}
	if p, _ := proposal.Find(ps, 3); p.Ticket != "" {
		t.Fatalf("#3 bare accept has ticket %q", p.Ticket)
	}
	for seq, want := range map[int]string{2: "became ticket FORGE-1", 3: "without a ticket", 4: "only an open proposal", 5: "null proposal", 99: "no proposal"} {
		_, err := proposal.CheckFromProposal(ps, seq, "cb@1#x")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CheckFromProposal(#%d) = %v, want %q", seq, err, want)
		}
	}
	if p, err := proposal.CheckFromProposal(ps, 6, "cb@1#6"); err != nil || p.Title != "Open" {
		t.Errorf("CheckFromProposal(#6) = %+v, %v; want the open proposal", p, err)
	}
}
