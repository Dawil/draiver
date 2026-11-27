package reconcile_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/Dawil/draiver/internal/agent"
	"github.com/Dawil/draiver/internal/agentmsg"
	"github.com/Dawil/draiver/internal/handbook"
	"github.com/Dawil/draiver/internal/reconcile"
)

// TestBringUpSelectsInvestigationPrompt (drv-071): when the daemon brings a
// session up, an investigation (its container spec.md is `type: investigation`)
// launches with the investigation protocol as its system-prompt append, in place
// of the daemon's ticket append; an ordinary ticket brought up by the same daemon
// keeps the ticket append byte-for-byte.
func TestBringUpSelectsInvestigationPrompt(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	const ticketAppend = "TICKET HANDBOOK (operator append)"

	w.newTicket(t, "PROJ-1")
	// An investigation container: the codebase ID as the ticket, typed investigation.
	if err := w.root.EnsureTicketDir("cb-app"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.root.SpecPath("cb-app"), []byte("---\nid: cb-app\ntitle: Investigations of cb-app\ntype: investigation\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.newTicket(t, "cb-app")

	f := &factory{}
	r, err := reconcile.New(reconcile.Options{
		Root:     w.root,
		Adapters: f.adapters,
		Actor:    "agent:claude-code",
		Proc:     newProc(),
		BaseSpec: agent.SessionSpec{SystemPromptAppend: ticketAppend},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	if err := r.Tick(ctx); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if f.count() != 2 {
		t.Fatalf("brought up %d sessions, want 2", f.count())
	}
	got := map[string]string{}
	for i := 0; i < f.count(); i++ {
		a := f.at(i)
		a.mu.Lock()
		env, sys := a.env, a.sysAppend
		a.mu.Unlock()
		for _, ticket := range []string{"PROJ-1", "cb-app"} {
			if slices.Contains(env, agentmsg.EnvTicket+"="+ticket) {
				got[ticket] = sys
			}
		}
	}
	if got["cb-app"] != handbook.Investigation() {
		t.Errorf("investigation launched with append %.60q…, want the investigation protocol", got["cb-app"])
	}
	if got["PROJ-1"] != ticketAppend {
		t.Errorf("ticket launched with append %.60q, want the daemon's ticket append %q", got["PROJ-1"], ticketAppend)
	}
}
