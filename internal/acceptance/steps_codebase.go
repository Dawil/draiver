package acceptance

import (
	"fmt"
	"os"
	"strings"

	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// These steps exercise drv-037's ticket-type model end to end over real on-disk
// specs and the real control fold (project.LoadAttempt / LoadAll): an ordinary
// ticket (absent / `type: ticket`) is untouched and an unknown type is rejected.
// The drv-037 `type: codebase` ledger is retired (drv-075, see
// steps_ledgerretire_drv075.go). The helpers below seed typed tickets for any
// scenario that needs a bare data root.

const cbAtt = "0001"

// seedTypedTicket writes a throwaway data root with one attempt whose spec carries
// the given `type:` line (pass "" for none), plus attempt.md and a created event —
// the minimal on-disk ticket project.LoadAttempt reads. The root is registered for
// cleanup on the World.
func seedTypedTicket(w *World, ticket, typeLine string) (store.Root, error) {
	dir, err := os.MkdirTemp("", "acc-cb-")
	if err != nil {
		return store.Root{}, err
	}
	w.defer_(func() { os.RemoveAll(dir) })
	root := store.Root{Dir: dir}
	if err := addTypedTicket(root, dir, ticket, typeLine); err != nil {
		return store.Root{}, err
	}
	return root, nil
}

// addTypedTicket writes one typed ticket (spec + attempt.md + created event) into an
// existing root, so a scenario can stand up several tickets side by side.
func addTypedTicket(root store.Root, repo, ticket, typeLine string) error {
	if err := root.EnsureAttemptDirs(ticket, cbAtt); err != nil {
		return err
	}
	spec := "---\nid: " + ticket + "\ntitle: " + ticket + " subject\n" + typeLine + "---\n\n# " + ticket + "\n"
	if err := os.WriteFile(root.SpecPath(ticket), []byte(spec), 0o644); err != nil {
		return err
	}
	meta := "---\nid: " + cbAtt + "\nticket: " + ticket + "\nrepo: " + repo + "\nbase: main\n---\n"
	if err := os.WriteFile(root.AttemptMetaPath(ticket, cbAtt), []byte(meta), 0o644); err != nil {
		return err
	}
	_, err := ticketlog.Append(root, ticket, cbAtt, event.Event{Type: "created", Actor: "agent:acceptance", Body: "start"})
	return err
}

func cbAppend(root store.Root, ticket string, e event.Event) error {
	e.Actor = "agent:acceptance"
	_, err := ticketlog.Append(root, ticket, cbAtt, e)
	return err
}

func cbLoad(w *World) (project.Attempt, error) {
	root := w.get("root").(store.Root)
	ticket := w.get("ticket").(string)
	return project.LoadAttempt(root, ticket, cbAtt)
}

// ---- an ordinary ticket is unaffected ----

func givenTicketNoType(w *World, sr *StepRun) error {
	root, err := seedTypedTicket(w, "ORD-1", "")
	if err != nil {
		return err
	}
	w.set("root", root)
	w.set("ticket", "ORD-1")
	return nil
}

func thenLoadsAsOrdinaryTicketRunning(w *World, sr *StepRun) error {
	a, err := cbLoad(w)
	if err != nil {
		return err
	}
	if a.Type != project.TypeTicket {
		return fmt.Errorf("Type = %q, want %q (an absent type defaults to ordinary)", a.Type, project.TypeTicket)
	}
	if a.State != project.Running {
		return fmt.Errorf("resting state = %q, want Running (an ordinary ticket is untouched)", a.State)
	}
	attachText(sr, "ordinary-ticket",
		"spec with no type: → type "+a.Type+", resting state "+string(a.State)+" (exactly as today)")
	return nil
}

// ---- validation: reject unknown ----

func givenSpecUnknownType(w *World, sr *StepRun) error {
	root, err := seedTypedTicket(w, "BAD-1", "type: codbase\n") // a typo
	if err != nil {
		return err
	}
	w.set("root", root)
	w.set("ticket", "BAD-1")
	return nil
}

func thenLoadingRejectedClearly(w *World, sr *StepRun) error {
	_, err := cbLoad(w)
	if err == nil {
		return fmt.Errorf("loading a ticket with an unknown type succeeded; want a reject-unknown error")
	}
	if !strings.Contains(err.Error(), "unknown ticket type") {
		return fmt.Errorf("error does not clearly name the unknown type: %v", err)
	}
	attachText(sr, "reject-unknown-type",
		"$ draiver recall BAD-1\nerror: "+err.Error())
	return nil
}
