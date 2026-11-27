package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/kb"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// TestNewRefusesCodebaseType (drv-075): the ledger type is retired, so `new
// --type codebase` — or an imported spec whose frontmatter says so — is refused
// with a pointer at investigations, writing nothing.
func TestNewRefusesCodebaseType(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	_, code, err := runE(t, "--data", data, "--actor", "human:test", "new", "LED-1", "--title", "L", "--repo", dir, "--base", "main", "--type", "codebase")
	if code == 0 || err == nil || !strings.Contains(err.Error(), "draiver investigation new") {
		t.Fatalf("new --type codebase: code=%d err=%v, want a refusal pointing at investigations", code, err)
	}
	if (store.Root{Dir: data}).Exists("LED-1") {
		t.Error("a refused new left a ticket behind")
	}
	spec := filepath.Join(dir, "spec.md")
	os.WriteFile(spec, []byte("---\ntitle: L\ntype: codebase\n---\n\n# L\n"), 0o644)
	_, code, err = runE(t, "--data", data, "--actor", "human:test", "new", "LED-2", "--spec", spec, "--repo", dir, "--base", "main")
	if code == 0 || err == nil || !strings.Contains(err.Error(), "draiver investigation new") {
		t.Fatalf("new --spec (type: codebase): code=%d err=%v, want a refusal", code, err)
	}
}

// seedLegacyLedger makes an ordinary ticket and then rewrites its spec to carry
// the retired `type: codebase`, the on-disk shape of a pre-drv-075 ledger.
func seedLegacyLedger(t *testing.T, data, id, repo string) {
	t.Helper()
	if out, code := run(t, "--data", data, "--actor", "human:test", "new", id, "--title", id+" beliefs", "--repo", repo, "--base", "main"); code != 0 {
		t.Fatalf("new %s: %s", id, out)
	}
	root := store.Root{Dir: data}
	b, err := os.ReadFile(root.SpecPath(id))
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), "---\n", "---\ntype: codebase\n", 1)
	if err := os.WriteFile(root.SpecPath(id), []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestMigrateLedgersCLI (drv-075 AC1): one investigation per ledger whose framing
// lists exactly the ledger's live beliefs (superseded ones excluded), the ledger
// archived, ordinary tickets untouched, and a rerun creates nothing.
func TestMigrateLedgersCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DRAIVER_CONFIG", filepath.Join(dir, "none.json"))
	data := filepath.Join(dir, "data")
	repo := filepath.Join(dir, "app")
	os.MkdirAll(repo, 0o755)
	seedLegacyLedger(t, data, "LED-1", repo)
	if out, code := run(t, "--data", data, "--actor", "human:test", "new", "T-1", "--title", "work", "--repo", repo, "--base", "main"); code != 0 {
		t.Fatal(out)
	}
	logf := func(args ...string) {
		t.Helper()
		if out, code := run(t, append([]string{"--data", data, "--actor", "agent:x"}, args...)...); code != 0 {
			t.Fatalf("%v: %s", args, out)
		}
	}
	logf("log", "LED-1", "--type", "gotcha", "--tag", "build", "OLDBELIEF the build needs make")
	logf("log", "LED-1", "--type", "gotcha", "--supersedes", "2", "--tag", "build", "LIVEBELIEF the build needs just go build")
	logf("attempt", "new", "LED-1", "--repo", repo, "--base", "main")
	logf("log", "LED-1@0002", "--type", "decision", "PERSPECTIVEBELIEF the store is append-only")

	out, code, err := runE(t, "--data", data, "--actor", "human:test", "investigation", "migrate-ledgers")
	if code != 0 {
		t.Fatalf("migrate-ledgers: %v\n%s", err, out)
	}
	if !strings.Contains(out, "migrated LED-1: 2 live belief(s) → investigation cb-app@1") {
		t.Fatalf("unexpected output:\n%s", out)
	}

	root := store.Root{Dir: data}
	events, err := ticketlog.Read(root, "cb-app", "0001")
	if err != nil {
		t.Fatal(err)
	}
	genesis := kb.Fold(events).Facts[0].Body
	for _, want := range []string{"LIVEBELIEF", "PERSPECTIVEBELIEF", "LED-1@0001", "LED-1@0002", "[build]"} {
		if !strings.Contains(genesis, want) {
			t.Errorf("investigation framing missing %q:\n%s", want, genesis)
		}
	}
	if strings.Contains(genesis, "OLDBELIEF") {
		t.Errorf("investigation framing carries a superseded belief:\n%s", genesis)
	}
	for _, att := range []string{"0001", "0002"} {
		a, err := project.LoadAttempt(root, "LED-1", att)
		if err != nil {
			t.Fatal(err)
		}
		if !a.Archived {
			t.Errorf("LED-1/%s not archived", att)
		}
	}
	if a, _ := project.LoadAttempt(root, "T-1", "0001"); a.Archived {
		t.Error("an ordinary ticket was archived")
	}
	inv, err := project.LoadAttempt(root, "cb-app", "0001")
	if err != nil {
		t.Fatal(err)
	}
	if inv.Live || inv.Enabled {
		t.Error("the migrated investigation was started")
	}

	out, code = run(t, "--data", data, "--actor", "human:test", "investigation", "migrate-ledgers")
	if code != 0 || !strings.Contains(out, "already migrated LED-1 → cb-app@1") || !strings.Contains(out, "0 investigation(s) created") {
		t.Fatalf("rerun:\n%s", out)
	}
	if ids, _ := root.ListAttempts("cb-app"); len(ids) != 1 {
		t.Errorf("rerun created more investigations: %v", ids)
	}
}
