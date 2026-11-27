package investigation_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/audit"
	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/proposal"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

var cb = codebase.Codebase{ID: "cb-app", Path: "/src/app"}

func newInv(t *testing.T, root store.Root, title, spec string) investigation.Created {
	t.Helper()
	snap := investigation.Snapshot{Taken: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC), TouchRateNote: investigation.TouchRateUnavailable,
		Metrics: json.RawMessage(`{"total":3}`), Summary: "3 finished attempt(s) on the codebase"}
	snap.Codebase.ID, snap.Codebase.Path = cb.ID, cb.Path
	c, err := investigation.Create(root, investigation.New{Codebase: cb, Title: title, Spec: spec, Actor: "human:t", Snapshot: snap})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return c
}

// Successive investigations are <cb-id>@1, @2, … each with an audited log, and
// the container is typed investigation so every attempt in it loads as one.
func TestCreateNumbersAndAudits(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	for i, want := range []string{"cb-app@1", "cb-app@2", "cb-app@3"} {
		c := newInv(t, root, "", "")
		if c.Address() != want {
			t.Fatalf("investigation %d: address %q, want %q", i, c.Address(), want)
		}
		res, err := audit.VerifyAttempt(root, c.Codebase, c.Attempt)
		if err != nil || !res.OK {
			t.Fatalf("audit %s: %+v %v", want, res, err)
		}
		a, err := project.LoadAttempt(root, c.Codebase, c.Attempt)
		if err != nil {
			t.Fatal(err)
		}
		if a.Type != project.TypeInvestigation || a.Repo != cb.Path {
			t.Fatalf("%s loaded as type %q repo %q", want, a.Type, a.Repo)
		}
		if got := attempt.Canonical(root, "cb-app", attempt.Short(c.Attempt)); got != c.Attempt {
			t.Fatalf("Canonical(%s) = %q, want %q", want, got, c.Attempt)
		}
	}
	if !investigation.IsContainer(root, "cb-app") {
		t.Fatal("cb-app is not recognised as an investigation container")
	}
}

// The creation (genesis) event records the framing and the metrics snapshot, and
// points at the full snapshot artefact.
func TestCreationEventRecordsFramingAndSnapshot(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	c := newInv(t, root, "Why is app touch heavy?", "Look at the escalations about migrations.")
	evs, err := ticketlog.Read(root, c.Codebase, c.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Type != "created" {
		t.Fatalf("log = %+v, want one created event", evs)
	}
	body := evs[0].Body
	for _, want := range []string{
		"Investigation cb-app@1 started: Why is app touch heavy?",
		"Look at the escalations about migrations.",
		"3 finished attempt(s) on the codebase",
		investigation.TouchRateUnavailable,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("creation body lacks %q:\n%s", want, body)
		}
	}
	if len(evs[0].Artefacts) != 1 || evs[0].Artefacts[0] != investigation.SnapshotArtefact {
		t.Fatalf("artefacts = %v, want [%s]", evs[0].Artefacts, investigation.SnapshotArtefact)
	}
	data, err := os.ReadFile(filepath.Join(root.ArtefactsDir(c.Codebase, c.Attempt), investigation.SnapshotArtefact))
	if err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Codebase struct{ ID string }
		Metrics  struct{ Total int }
	}
	if err := json.Unmarshal(data, &snap); err != nil || snap.Codebase.ID != "cb-app" || snap.Metrics.Total != 3 {
		t.Fatalf("snapshot artefact = %s (%v)", data, err)
	}
}

// A cb- directory that isn't an investigation container is refused, not retyped.
func TestCreateRefusesForeignContainer(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	if err := root.EnsureTicketDir("cb-app"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root.SpecPath("cb-app"), []byte("---\nid: cb-app\ntitle: x\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := investigation.Create(root, investigation.New{Codebase: cb, Actor: "human:t"}); err == nil {
		t.Fatal("Create over a plain ticket dir succeeded")
	}
	if investigation.IsContainer(root, "cb-app") {
		t.Fatal("a plain ticket is reported as an investigation container")
	}
}

// TestInvestigationDoneFollowsProposals (drv-072): an investigation's derived
// state is Done only when it has a proposal and every live one is settled; a
// stray `done` event does not finish it.
func TestInvestigationDoneFollowsProposals(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	c := newInv(t, root, "", "")
	state := func() project.State {
		t.Helper()
		a, err := project.LoadAttempt(root, c.Codebase, c.Attempt)
		if err != nil {
			t.Fatal(err)
		}
		return a.State
	}
	app := func(e event.Event) event.Event {
		t.Helper()
		w, err := ticketlog.Append(root, c.Codebase, c.Attempt, e)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	app(event.Event{Type: "done", Actor: "human:t", Body: "stray"})
	if s := state(); s == project.Done {
		t.Fatalf("no proposals: state %s, want not Done", s)
	}
	p := app(event.Event{Type: proposal.TypeProposal, Actor: "agent:x", Body: proposal.ProposalBody("Add a line", "why")})
	n := app(event.Event{Type: proposal.TypeProposal, Actor: "agent:x", Outcome: proposal.OutcomeNone, Body: proposal.ProposalBody(proposal.NullTitle, "why not")})
	app(event.Event{Type: proposal.TypeAccept, Actor: "human:t", Refs: []int{p.Seq}})
	if s := state(); s == project.Done {
		t.Fatalf("one unsettled: state %s, want not Done", s)
	}
	app(event.Event{Type: proposal.TypeReject, Actor: "human:t", Refs: []int{n.Seq}})
	if s := state(); s != project.Done {
		t.Fatalf("all settled: state %s, want Done", s)
	}
	if res, _ := audit.VerifyAttempt(root, c.Codebase, c.Attempt); !res.OK {
		t.Fatalf("audit: %s", res.Reason)
	}
}
