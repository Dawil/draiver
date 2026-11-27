package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// resetFlagsChanged clears pflag's per-flag Changed state across the whole
// command tree. Unlike the bound value vars (reset above), Changed is cobra
// internal state that persists across the shared rootCmd between run() calls;
// a verb that consults Flags().Changed (e.g. `attempt set`, to tell an omitted
// flag from an explicit empty one) would otherwise see a stale "changed" from a
// prior test.
func resetFlagsChanged(c *cobra.Command) {
	c.Flags().VisitAll(func(f *pflag.Flag) { f.Changed = false })
	for _, sub := range c.Commands() {
		resetFlagsChanged(sub)
	}
}

// run executes the root command with args and returns combined output and the
// exit code Execute would produce. Package-level flag vars are reset first so
// tests don't contaminate each other.
func run(t *testing.T, args ...string) (string, int) {
	t.Helper()
	out, code, _ := runE(t, args...)
	return out, code
}

// runE is run's sibling that also returns the raw error. The root command sets
// SilenceErrors, so a failing command writes nothing to the output buffer — a test
// that asserts on the *message* (e.g. the review gate's refusal text) must read the
// returned error, not out.
func runE(t *testing.T, args ...string) (string, int, error) {
	t.Helper()
	resetForRun(t)

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs(args)

	err := rootCmd.Execute()
	code := 0
	if err != nil {
		var ee *exitError
		if errors.As(err, &ee) {
			code = ee.code
		} else {
			code = 1
		}
	}
	return out.String(), code, err
}

// resetForRun resets the package-level flag vars and env a run reads, so tests
// don't contaminate each other.
func resetForRun(t *testing.T) {
	t.Helper()
	dataFlag, actorFlag, attemptFlag = "", "", ""
	logType = ""
	logRefs, logArtefacts, escalateArtefacts = nil, nil, nil
	logURLs, logLinks, reviewURLs, reviewLinks = nil, nil, nil, nil
	logSupersedes, logTags = nil, nil
	recallChain, recallType, recallGrep, recallAll, recallTags = 0, "", "", false, nil
	recallTagList = false
	newTitle, newProject, newTeam, newAssignee, newSpecFile = "", "", "", "", ""
	newTool, newModel, newRepo, newBase = "", "", "", ""
	newType = ""
	dependsWants, dependsAfter, dependsRequires = nil, nil, nil
	attemptTool, attemptModel, attemptFrom, attemptRepo, attemptBase = "", "", "", "", ""
	attemptName = ""
	attemptSetTool, attemptSetModel, attemptSetRepo, attemptSetBase = "", "", "", ""
	inboxMine = false
	codebaseJSON, codebaseAddID = false, ""
	ctlLogsFollow, ctlLogsJSON = false, false
	ctlStatusAll = false
	canaryRepo = ""
	canaryMinPrefix, canaryReadFloor = 0, 0
	mergeDryRun, mergeSync, landEscalate, landNoEscalate = false, false, false, false
	mergeRemote = ""
	archiveAccepted, archiveAbandoned = false, false
	resolveByFlag = ""
	logByFlag = ""
	logTo, reviewIgnoreUnread = "", false
	configRepoRemote, configRepoBranch, configRepoRung = "", "", ""
	testLog, testDetach, testOnly = false, false, false
	testFocusTags, testFocusDir, testFocusName, testSelect = "", "", "", ""
	parkClear = false
	migrateLedgersDryRun = false
	forkPrint = false
	reportJSON, reportRun, reportOut = "", "", ""
	reportInline, reportDemo = true, false
	t.Setenv("DRAIVER_ATTEMPT", "")
	// Never inherit a live supervised session's env (drvctl-059) from the shell the
	// suite happens to run in; the messages tests opt back in via setSessionEnv.
	sessionEnvMu.Lock()
	optIn := sessionEnvOptIn[t.Name()]
	sessionEnvMu.Unlock()
	if !optIn {
		t.Setenv("DRAIVER_SESSION_TICKET", "")
		t.Setenv("DRAIVER_SESSION_ATTEMPT", "")
		t.Setenv("DRAIVER_SESSION_SEQ", "")
	}
	resetFlagsChanged(rootCmd)
}

// newTicket creates a data root and a ticket "PROJ-1", returning the root. The
// repo path is a required attribute now (drvctl-017); the data dir doubles as a
// placeholder since these tests never bring the attempt up.
func newTicket(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, code := run(t, "--data", dir, "--actor", "human:test", "new", "PROJ-1", "--title", "Test", "--repo", dir); code != 0 {
		t.Fatalf("new exited %d", code)
	}
	return dir
}

func TestNewScaffolds(t *testing.T) {
	dir := newTicket(t)
	root := store.Root{Dir: dir}

	spec, err := os.ReadFile(root.SpecPath("PROJ-1"))
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	if !strings.Contains(string(spec), "id: PROJ-1") || !strings.Contains(string(spec), "title: Test") {
		t.Errorf("spec missing identity frontmatter:\n%s", spec)
	}
	// The scaffold carries the drv-015 acceptance-criteria convention so every new
	// ticket prompts for the plain-text statements of done that the attempt's agent
	// translates into Gherkin features.
	if !strings.Contains(string(spec), "## Acceptance criteria") {
		t.Errorf("spec missing the acceptance-criteria convention heading:\n%s", spec)
	}

	events, err := ticketlog.Read(root, "PROJ-1", "0001")
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if len(events) != 1 || events[0].Type != "created" {
		t.Fatalf("expected one created event, got %+v", events)
	}

	// A second new on the same id must refuse.
	if _, code := run(t, "--data", dir, "--actor", "human:test", "new", "PROJ-1"); code == 0 {
		t.Error("expected nonzero exit re-creating an existing ticket")
	}
}

func TestLogAppendsTypedEvent(t *testing.T) {
	dir := newTicket(t)
	out, code := run(t, "--data", dir, "--actor", "agent:x", "log", "PROJ-1", "cgo needed", "--type", "gotcha")
	if code != 0 {
		t.Fatalf("log exited %d: %s", code, out)
	}
	events, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-1", "0001")
	last := events[len(events)-1]
	if last.Type != "gotcha" || last.Body != "cgo needed" || last.Actor != "agent:x" {
		t.Errorf("unexpected event: %+v", last)
	}
}

func TestLogRequiresType(t *testing.T) {
	dir := newTicket(t)
	if _, code := run(t, "--data", dir, "log", "PROJ-1", "msg"); code == 0 {
		t.Error("expected nonzero exit without --type")
	}
}

func TestEscalateExitsWithGateCode(t *testing.T) {
	dir := newTicket(t)
	out, code := run(t, "--data", dir, "--actor", "agent:x", "escalate", "PROJ-1", "need prod creds")
	if code != ExitEscalated {
		t.Fatalf("escalate exit = %d want %d", code, ExitEscalated)
	}
	if !strings.Contains(out, "halting") {
		t.Errorf("escalate output missing halt notice: %q", out)
	}
	events, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-1", "0001")
	last := events[len(events)-1]
	if last.Type != "escalation" {
		t.Errorf("last event = %q want escalation", last.Type)
	}
}

func TestResolveLinksToEscalation(t *testing.T) {
	dir := newTicket(t)
	run(t, "--data", dir, "--actor", "agent:x", "escalate", "PROJ-1", "which base image?")
	// escalation is seq 2 (created=1).
	out, code := run(t, "--data", dir, "--actor", "human:dave", "resolve", "PROJ-1", "2", "use bookworm")
	if code != 0 {
		t.Fatalf("resolve exited %d: %s", code, out)
	}
	events, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-1", "0001")
	last := events[len(events)-1]
	if last.Type != "resolution" || len(last.Refs) != 1 || last.Refs[0] != 2 {
		t.Errorf("resolution not linked: %+v", last)
	}
}

func TestResolveRejectsNonEscalation(t *testing.T) {
	dir := newTicket(t)
	// seq 1 is the created event, not an escalation.
	if _, code := run(t, "--data", dir, "resolve", "PROJ-1", "1", "nope"); code == 0 {
		t.Error("expected nonzero exit resolving a non-escalation event")
	}
	if _, code := run(t, "--data", dir, "resolve", "PROJ-1", "99", "nope"); code == 0 {
		t.Error("expected nonzero exit resolving a missing seq")
	}
}

// seedParentChild creates a data root with a parent PROJ-1 that `wants:` a child
// PROJ-2, and escalates the child so seq 2 is an open escalation on PROJ-2.
func seedParentChild(t *testing.T) string {
	t.Helper()
	dir := newTicket(t) // PROJ-1
	if _, code := run(t, "--data", dir, "--actor", "human:test", "new", "PROJ-2", "--title", "Child", "--repo", dir); code != 0 {
		t.Fatal("new child exited nonzero")
	}
	if _, code := run(t, "--data", dir, "depends", "PROJ-1", "--wants", "PROJ-2"); code != 0 {
		t.Fatal("depends exited nonzero")
	}
	if _, code := run(t, "--data", dir, "--actor", "agent:child", "escalate", "PROJ-2", "which endpoint?"); code != ExitEscalated {
		t.Fatal("child escalate did not gate")
	}
	return dir
}

// A parent that `wants:` a child may resolve the child's escalation with --by; the
// resolution lands on the CHILD's log, references the escalation, and is stamped
// with parent: provenance distinct from any human actor. drvctl-050 acceptance.
func TestResolveByParentUnblocksChild(t *testing.T) {
	dir := seedParentChild(t)
	out, code := run(t, "--data", dir, "--actor", "agent:parent", "resolve", "PROJ-2", "2", "the endpoint is /v2/foo", "--by", "PROJ-1")
	if code != 0 {
		t.Fatalf("resolve --by exited %d: %s", code, out)
	}
	if !strings.Contains(out, "by PROJ-1") {
		t.Errorf("output missing by-provenance: %q", out)
	}
	events, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
	last := events[len(events)-1]
	if last.Type != "resolution" {
		t.Errorf("--by wrote a %q, not a resolution (unblock ≠ ratify)", last.Type)
	}
	if len(last.Refs) != 1 || last.Refs[0] != 2 {
		t.Errorf("resolution not linked to escalation #2: %+v", last.Refs)
	}
	if last.Actor != "parent:PROJ-1" {
		t.Errorf("provenance actor = %q want parent:PROJ-1 (distinct from a human)", last.Actor)
	}
	// The child is unblocked: no open escalation remains.
	if a, _ := project.LoadAttempt(store.Root{Dir: dir}, "PROJ-2", "0001"); a.State == project.NeedsMe {
		t.Errorf("child still NeedsMe after --by resolve")
	}
}

// A parent that does NOT `wants:` the child is refused, and nothing is written —
// authorisation rides on the edge. drvctl-050 acceptance.
func TestResolveByUnauthorizedWritesNothing(t *testing.T) {
	dir := seedParentChild(t)
	// PROJ-3 exists but does not want PROJ-2.
	if _, code := run(t, "--data", dir, "--actor", "human:test", "new", "PROJ-3", "--title", "Stranger", "--repo", dir); code != 0 {
		t.Fatal("new PROJ-3 exited nonzero")
	}
	before, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
	_, code, err := runE(t, "--data", dir, "resolve", "PROJ-2", "2", "sneaky", "--by", "PROJ-3")
	if code == 0 {
		t.Fatal("expected nonzero exit resolving unauthorized")
	}
	if err == nil || !strings.Contains(err.Error(), "does not want") || !strings.Contains(err.Error(), "not authorized") {
		t.Errorf("error = %v, want a 'does not want … not authorized' refusal", err)
	}
	after, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
	if len(after) != len(before) {
		t.Errorf("unauthorized --by wrote to the log: %d events, was %d", len(after), len(before))
	}
	// The child is still blocked — the refusal did not touch its escalation.
	if a, _ := project.LoadAttempt(store.Root{Dir: dir}, "PROJ-2", "0001"); a.State != project.NeedsMe {
		t.Errorf("child state = %q want NeedsMe (refusal left it blocked)", a.State)
	}
}

// enablePreDigestParent turns PROJ-1 into an enabled pre-digest coordinator, the
// state under which a child escalation moves up rather than surfacing to the human.
func enablePreDigestParent(t *testing.T, dir string) {
	t.Helper()
	if _, code := run(t, "--data", dir, "--actor", "human:test", "ctl", "enable", "PROJ-1@0001"); code != 0 {
		t.Fatal("ctl enable exited nonzero")
	}
	if _, code := run(t, "--data", dir, "--actor", "human:test", "ctl", "supervision", "PROJ-1@0001", "pre-digest"); code != 0 {
		t.Fatal("ctl supervision exited nonzero")
	}
}

// Under pre-digest, a child escalation moved up to its parent drops out of the
// human inbox; under passthrough (the default) it stays. drvctl-050 acceptance.
func TestInboxExcludesMovedUpChild(t *testing.T) {
	dir := seedParentChild(t)
	// Passthrough (default): the child's escalation is in the inbox.
	if out, code := run(t, "--data", dir, "inbox"); code != 0 || !strings.Contains(out, "PROJ-2/0001 #2") {
		t.Fatalf("passthrough inbox should list the child escalation, got %q (code %d)", out, code)
	}
	enablePreDigestParent(t, dir)
	out, code := run(t, "--data", dir, "inbox")
	if code != 0 {
		t.Fatalf("inbox exited %d: %s", code, out)
	}
	if strings.Contains(out, "PROJ-2") {
		t.Errorf("moved-up child still in inbox: %q", out)
	}
	if !strings.Contains(out, "inbox clear") {
		t.Errorf("inbox not clear after move-up: %q", out)
	}
}

// Under pre-digest, status projects the moved-up child as Pending, off the Needs-me
// tally; under passthrough it counts in Needs-me. drvctl-050 acceptance.
func TestStatusProjectsMovedUpChildAsPending(t *testing.T) {
	dir := seedParentChild(t)
	if out, _ := run(t, "--data", dir, "status"); !strings.Contains(out, "Needs me: 1") {
		t.Fatalf("passthrough status should count the child in Needs me: %q", out)
	}
	enablePreDigestParent(t, dir)
	out, code := run(t, "--data", dir, "status")
	if code != 0 {
		t.Fatalf("status exited %d: %s", code, out)
	}
	if !strings.Contains(out, "Needs me: 0") {
		t.Errorf("moved-up child still counted in Needs me: %q", out)
	}
	if strings.Contains(out, "[Needs me] PROJ-2") {
		t.Errorf("moved-up child still listed under Needs me: %q", out)
	}
}

// A --by resolution that does not actually unblock the child is self-correcting:
// the child re-escalates on resume and re-projects as moved-up (still off the human
// inbox while the pre-digest parent stands). drvctl-050 loop-closure acceptance.
func TestResolveByReEscalationReProjects(t *testing.T) {
	dir := seedParentChild(t)
	enablePreDigestParent(t, dir)
	// Parent unblocks escalation #2 with an answer that turns out insufficient.
	if _, code := run(t, "--data", dir, "--actor", "agent:parent", "resolve", "PROJ-2", "2", "try /v1", "--by", "PROJ-1"); code != 0 {
		t.Fatal("first --by resolve failed")
	}
	if out, _ := run(t, "--data", dir, "status"); !strings.Contains(out, "Needs me: 0") {
		t.Fatalf("child should be unblocked after resolve: %q", out)
	}
	// The child resumes, finds the answer wrong, and re-escalates (new escalation).
	if _, code := run(t, "--data", dir, "--actor", "agent:child", "escalate", "PROJ-2", "/v1 404s too"); code != ExitEscalated {
		t.Fatal("re-escalate did not gate")
	}
	// It is Needs-me on its own log again, but the standing pre-digest parent moves it
	// back up — still off the human inbox, re-projected correctly.
	if a, _ := project.LoadAttempt(store.Root{Dir: dir}, "PROJ-2", "0001"); a.State != project.NeedsMe {
		t.Errorf("child log state = %q want NeedsMe after re-escalation", a.State)
	}
	if out, _ := run(t, "--data", dir, "status"); !strings.Contains(out, "Needs me: 0") {
		t.Errorf("re-escalated child not re-projected as moved-up: %q", out)
	}
	if out, _ := run(t, "--data", dir, "inbox"); strings.Contains(out, "PROJ-2") {
		t.Errorf("re-escalated child leaked back into the human inbox: %q", out)
	}
}

// A parent that `wants:` a child may push a durable fact into it with `log --by`;
// the fact lands on the CHILD's log, carries the given type/body, and is stamped
// with parent: provenance distinct from any human actor. drvctl-054 acceptance (AC1).
func TestLogByParentDirectsChild(t *testing.T) {
	dir := seedParentChild(t)
	before, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
	out, code := run(t, "--data", dir, "--actor", "agent:parent", "log", "PROJ-2",
		"use the /v2 endpoint; /v1 is deprecated", "--type", "decision", "--by", "PROJ-1")
	if code != 0 {
		t.Fatalf("log --by exited %d: %s", code, out)
	}
	if !strings.Contains(out, "by PROJ-1") {
		t.Errorf("output missing by-provenance: %q", out)
	}
	after, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
	if len(after) != len(before)+1 {
		t.Fatalf("log --by wrote %d events, want one more than %d", len(after), len(before))
	}
	last := after[len(after)-1]
	if last.Type != "decision" || last.Body != "use the /v2 endpoint; /v1 is deprecated" {
		t.Errorf("unexpected fact written: %+v", last)
	}
	if last.Actor != "parent:PROJ-1" {
		t.Errorf("provenance actor = %q want parent:PROJ-1 (distinct from a human)", last.Actor)
	}
}

// The bright line: `log --by` can never write a `review` or `done`, even for an
// authorized parent — edge-authorised writes are facts, never ratification. The
// refusal is nonzero and writes nothing. drvctl-054 acceptance (AC2).
func TestLogByCannotRatify(t *testing.T) {
	for _, typ := range []string{"review", "done"} {
		dir := seedParentChild(t)
		before, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
		_, code, err := runE(t, "--data", dir, "--actor", "agent:parent", "log", "PROJ-2",
			"looks done to me", "--type", typ, "--by", "PROJ-1")
		if code == 0 {
			t.Fatalf("log --by --type %s should refuse (direct ≠ ratify)", typ)
		}
		if err == nil || !strings.Contains(err.Error(), typ) {
			t.Errorf("--type %s refusal = %v, want a message naming the type", typ, err)
		}
		after, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
		if len(after) != len(before) {
			t.Errorf("--type %s refusal wrote to the log: %d events, was %d", typ, len(after), len(before))
		}
	}
}

// An unauthorized `--by` (the parent does not `wants:` the child) is refused with a
// nonzero exit and nothing is written — authorisation rides on the edge, exactly as
// for resolve --by. drvctl-054 acceptance (AC3).
func TestLogByUnauthorizedWritesNothing(t *testing.T) {
	dir := seedParentChild(t)
	// PROJ-3 exists but does not want PROJ-2.
	if _, code := run(t, "--data", dir, "--actor", "human:test", "new", "PROJ-3", "--title", "Stranger", "--repo", dir); code != 0 {
		t.Fatal("new PROJ-3 exited nonzero")
	}
	before, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
	_, code, err := runE(t, "--data", dir, "log", "PROJ-2", "sneaky direction", "--type", "note", "--by", "PROJ-3")
	if code == 0 {
		t.Fatal("expected nonzero exit logging unauthorized")
	}
	if err == nil || !strings.Contains(err.Error(), "does not want") || !strings.Contains(err.Error(), "not authorized") {
		t.Errorf("error = %v, want a 'does not want … not authorized' refusal", err)
	}
	after, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-2", "0001")
	if len(after) != len(before) {
		t.Errorf("unauthorized --by wrote to the log: %d events, was %d", len(after), len(before))
	}
}

func TestReviewAndDone(t *testing.T) {
	dir := newTicket(t)
	run(t, "--data", dir, "--actor", "agent:x", "review", "PROJ-1")
	run(t, "--data", dir, "--actor", "human:dave", "done", "PROJ-1")
	events, _ := ticketlog.Read(store.Root{Dir: dir}, "PROJ-1", "0001")
	if events[len(events)-2].Type != "review" || events[len(events)-1].Type != "done" {
		t.Errorf("expected review then done, got %q %q",
			events[len(events)-2].Type, events[len(events)-1].Type)
	}
}

// A decision logged against a Review attempt reopens it: Review -> Running,
// with the decision body as the recorded reason. This is the first-class
// Review -> Running transition — no escalate/resolve workaround.
func TestDecisionAfterReviewReopensToRunning(t *testing.T) {
	dir := newTicket(t)
	root := store.Root{Dir: dir}

	if _, code := run(t, "--data", dir, "--actor", "agent:x", "review", "PROJ-1", "claims done"); code != 0 {
		t.Fatalf("review exited %d", code)
	}
	if m, _ := project.LoadAttempt(root, "PROJ-1", "0001"); m.State != project.Review {
		t.Fatalf("state after review = %q want Review", m.State)
	}

	reason := "verification surfaced missing scope; back to work"
	if out, code := run(t, "--data", dir, "--actor", "human:dave", "log", "PROJ-1", reason, "--type", "decision"); code != 0 {
		t.Fatalf("log decision exited %d: %s", code, out)
	}

	m, err := project.LoadAttempt(root, "PROJ-1", "0001")
	if err != nil {
		t.Fatal(err)
	}
	if m.State != project.Running {
		t.Errorf("state after reopening decision = %q want Running", m.State)
	}
	last := m.Events[len(m.Events)-1]
	if last.Type != "decision" || last.Body != reason {
		t.Errorf("reopen reason not recorded on the log: %+v", last)
	}
}

// specTitle returns the title project derives from a written ticket's spec.md,
// the same value the board shows.
func specTitle(t *testing.T, dir, id string) string {
	t.Helper()
	m, err := project.LoadAttempt(store.Root{Dir: dir}, id, "0001")
	if err != nil {
		t.Fatalf("load attempt %s: %v", id, err)
	}
	return m.Title
}

// A title-less import carried by --title yields a titled ticket, and the design
// doc's body survives verbatim.
func TestSpecImportInjectsTitle(t *testing.T) {
	dir := t.TempDir()
	specFile := filepath.Join(dir, "imported.md")
	os.WriteFile(specFile, []byte("# Imported design\n\nbody"), 0o644)
	if _, code := run(t, "--data", dir, "new", "PROJ-2", "--spec", specFile, "--title", "Real Title", "--repo", dir); code != 0 {
		t.Fatalf("new --spec --title exited %d", code)
	}
	got, _ := os.ReadFile(store.Root{Dir: dir}.SpecPath("PROJ-2"))
	if !strings.Contains(string(got), "Imported design") {
		t.Errorf("imported body not preserved:\n%s", got)
	}
	if got := specTitle(t, dir, "PROJ-2"); got != "Real Title" {
		t.Errorf("title = %q, want injected %q", got, "Real Title")
	}
}

// An import whose frontmatter already carries a title needs no --title.
func TestSpecImportUsesFrontmatterTitle(t *testing.T) {
	dir := t.TempDir()
	specFile := filepath.Join(dir, "imported.md")
	os.WriteFile(specFile, []byte("---\ntitle: From Frontmatter\n---\n\nbody"), 0o644)
	if _, code := run(t, "--data", dir, "new", "PROJ-3", "--spec", specFile, "--repo", dir); code != 0 {
		t.Fatalf("new --spec exited %d", code)
	}
	if got := specTitle(t, dir, "PROJ-3"); got != "From Frontmatter" {
		t.Errorf("title = %q, want %q", got, "From Frontmatter")
	}
}

// No title from any source is rejected, and nothing is written.
func TestNewRequiresTitle(t *testing.T) {
	dir := t.TempDir()
	if _, code := run(t, "--data", dir, "new", "PROJ-4"); code == 0 {
		t.Error("expected nonzero exit creating a title-less ticket")
	}
	if (store.Root{Dir: dir}).Exists("PROJ-4") {
		t.Error("rejected new left an orphan ticket dir")
	}

	// A blank/whitespace --title counts as unset.
	if _, code := run(t, "--data", dir, "new", "PROJ-4", "--title", "   "); code == 0 {
		t.Error("expected nonzero exit for a whitespace-only title")
	}

	// A title-less import with no --title is rejected too.
	specFile := filepath.Join(dir, "prose.md")
	os.WriteFile(specFile, []byte("# just prose\n"), 0o644)
	if _, code := run(t, "--data", dir, "new", "PROJ-4", "--spec", specFile); code == 0 {
		t.Error("expected nonzero exit importing a title-less doc without --title")
	}
	if (store.Root{Dir: dir}).Exists("PROJ-4") {
		t.Error("rejected import left an orphan ticket dir")
	}
}

// A title but no --repo is rejected, and nothing is written — the repo is a
// required attribute now (drvctl-017), refused up front with no orphan.
func TestNewRequiresRepo(t *testing.T) {
	dir := t.TempDir()
	if _, code := run(t, "--data", dir, "new", "PROJ-6", "--title", "Has a title"); code == 0 {
		t.Error("expected nonzero exit creating a repo-less ticket")
	}
	if (store.Root{Dir: dir}).Exists("PROJ-6") {
		t.Error("rejected new left an orphan ticket dir")
	}

	// A whitespace-only --repo counts as unset.
	if _, code := run(t, "--data", dir, "new", "PROJ-6", "--title", "Has a title", "--repo", "   "); code == 0 {
		t.Error("expected nonzero exit for a whitespace-only repo")
	}
	if (store.Root{Dir: dir}).Exists("PROJ-6") {
		t.Error("rejected new left an orphan ticket dir")
	}
}

// A title carrying YAML metacharacters (a colon, a quote) must survive
// scaffolding into valid frontmatter and round-trip through the same read path
// the board and brief use. Before the scaffolder quoted the value, an unquoted
// `title: Foo: bar` produced invalid YAML and every later LoadAttempt died with
// "mapping values are not allowed in this context".
func TestNewTitleWithYAMLMetacharsRoundTrips(t *testing.T) {
	cases := map[string]string{
		"PROJ-COLON":  "Fix: the parser",
		"PROJ-DQUOTE": `Handle "quoted" titles`,
		"PROJ-SQUOTE": "It's a colon: really",
		"PROJ-HASH":   "#leading-hash and: colon",
	}
	for id, title := range cases {
		dir := t.TempDir()
		if _, code := run(t, "--data", dir, "new", id, "--title", title, "--repo", dir); code != 0 {
			t.Fatalf("new %s exited %d", id, code)
		}
		// LoadAttempt parses the spec frontmatter — it must not choke, and the
		// title must come back byte-identical.
		if got := specTitle(t, dir, id); got != title {
			t.Errorf("%s title = %q, want %q", id, got, title)
		}
	}
}

// The project/team/assignee scaffold flags are free-text too, so a colon- or
// quote-bearing value must also yield parseable frontmatter that round-trips.
func TestNewFlagFieldsWithYAMLMetacharsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	code := 0
	_, code = run(t, "--data", dir, "new", "PROJ-FLAGS", "--title", "Plain", "--repo", dir,
		"--project", "Team: A", "--team", `He said "go"`, "--assignee", "a:b")
	if code != 0 {
		t.Fatalf("new exited %d", code)
	}
	// An unquoted `project: Team: A` line would make the whole frontmatter block
	// invalid, so LoadAttempt parsing at all proves every field encoded safely;
	// Assignee (the one flag field on Attempt) additionally checks the round-trip.
	m, err := project.LoadAttempt(store.Root{Dir: dir}, "PROJ-FLAGS", "0001")
	if err != nil {
		t.Fatalf("LoadAttempt choked on flag metacharacters: %v", err)
	}
	if m.Assignee != "a:b" {
		t.Errorf("assignee = %q, want %q", m.Assignee, "a:b")
	}
}

// The `title` command shares injectTitle with `new --spec`, so a colon- or
// quote-bearing retitle must also produce parseable frontmatter.
func TestTitleCommandWithYAMLMetacharsRoundTrips(t *testing.T) {
	dir := newTicket(t)
	want := `Rename to "Board": v2`
	if _, code := run(t, "--data", dir, "title", "PROJ-1", want); code != 0 {
		t.Fatalf("title exited %d", code)
	}
	if got := specTitle(t, dir, "PROJ-1"); got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
}

// Supplying a title from both sources is ambiguous and rejected.
func TestNewRejectsDoubleTitle(t *testing.T) {
	dir := t.TempDir()
	specFile := filepath.Join(dir, "imported.md")
	os.WriteFile(specFile, []byte("---\ntitle: From Frontmatter\n---\n\nbody"), 0o644)
	if _, code := run(t, "--data", dir, "new", "PROJ-5", "--spec", specFile, "--title", "From Flag"); code == 0 {
		t.Error("expected nonzero exit when title is set by both sources")
	}
}
