package codebase

import (
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/store"
)

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"/home/u/Projects/draiver":    "draiver",
		"/home/u/Projects/Garden_Sim": "garden-sim",
		"/home/u/x/":                  "x",
		"/":                           "repo",
		"/a/---":                      "repo",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateTicketIDRefusesReservedPrefix(t *testing.T) {
	for _, id := range []string{"cb-x", "CB-draiver", "cb-"} {
		err := ValidateTicketID(id)
		if err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("ValidateTicketID(%q) = %v, want a refusal naming the rule", id, err)
		}
	}
	for _, id := range []string{"drv-069", "cbx-1", "acb-1"} {
		if err := ValidateTicketID(id); err != nil {
			t.Errorf("ValidateTicketID(%q) = %v, want nil", id, err)
		}
	}
}

func TestValidateID(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	for _, bad := range []string{"draiver", "cb-", "cb-Foo", "cb--x", "cb-x-", "drv-069", "cb-a_b"} {
		if err := ValidateID(root, bad); err == nil || !strings.Contains(err.Error(), "cb-<slug>") {
			t.Errorf("ValidateID(%q) = %v, want refusal naming the rule", bad, err)
		}
	}
	for _, ok := range []string{"cb-draiver", "cb-a1-b2"} {
		if err := ValidateID(root, ok); err != nil {
			t.Errorf("ValidateID(%q) = %v", ok, err)
		}
	}
	// A legacy ticket dir with a cb- name blocks that ID.
	if err := root.EnsureTicketDir("cb-legacy"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateID(root, "cb-legacy"); err == nil || !strings.Contains(err.Error(), "ticket") {
		t.Errorf("ValidateID over an existing ticket = %v, want refusal", err)
	}
}

func mkAttempt(t *testing.T, root store.Root, ticket, repo string) {
	t.Helper()
	if err := root.EnsureTicketDir(ticket); err != nil {
		t.Fatal(err)
	}
	if _, err := attempt.Create(root, ticket, attempt.New{Repo: repo, Actor: "agent:test"}); err != nil {
		t.Fatal(err)
	}
}

func TestSyncIsDeterministicAndIdempotent(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	mkAttempt(t, root, "T-1", "/p/one/app")
	mkAttempt(t, root, "T-1", "/p/one/app/") // same path, trailing slash
	mkAttempt(t, root, "T-2", "/p/two/app")  // slug collision
	mkAttempt(t, root, "T-3", "/p/lib")

	counts, err := RecordedPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 3 || counts["/p/one/app"] != 2 {
		t.Fatalf("RecordedPaths = %v", counts)
	}
	paths := []string{"/p/two/app", "/p/lib", "/p/one/app"}
	reg, added, err := Sync(root, paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 3 {
		t.Fatalf("added %d, want 3", len(added))
	}
	want := map[string]string{"/p/one/app": "cb-app", "/p/two/app": "cb-app-2", "/p/lib": "cb-lib"}
	for p, id := range want {
		c, ok := reg.ByPath(p)
		if !ok || c.ID != id {
			t.Errorf("%s → %+v, want %s", p, c, id)
		}
	}
	// Twice: same IDs, nothing added.
	reg2, added2, err := Sync(root, paths)
	if err != nil || len(added2) != 0 {
		t.Fatalf("second sync added %v err %v", added2, err)
	}
	for p, id := range want {
		if c, _ := reg2.ByPath(p); c.ID != id {
			t.Errorf("second sync %s → %s, want %s", p, c.ID, id)
		}
	}
	// A fresh root with the same input in a different order assigns the same IDs.
	other := store.Root{Dir: t.TempDir()}
	reg3, _, err := Sync(other, []string{"/p/lib", "/p/one/app", "/p/two/app"})
	if err != nil {
		t.Fatal(err)
	}
	for p, id := range want {
		if c, _ := reg3.ByPath(p); c.ID != id {
			t.Errorf("fresh root %s → %s, want %s", p, c.ID, id)
		}
	}
}

func TestSyncSkipsTicketNamedIDs(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	if err := root.EnsureTicketDir("cb-app"); err != nil {
		t.Fatal(err)
	}
	reg, _, err := Sync(root, []string{"/x/app"})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := reg.ByPath("/x/app"); c.ID != "cb-app-2" {
		t.Errorf("got %s, want cb-app-2 (cb-app is a ticket dir)", c.ID)
	}
}

func TestRenameAndAdd(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	if _, _, err := Sync(root, []string{"/x/app", "/x/lib"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Rename(root, "cb-app", "drv-1"); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("rename to a ticket-shaped id = %v, want refusal naming the rule", err)
	}
	if _, err := Rename(root, "cb-app", "cb-lib"); err == nil || !strings.Contains(err.Error(), "already used") {
		t.Errorf("rename onto a taken id = %v", err)
	}
	c, err := Rename(root, "/x/app", "cb-main-app")
	if err != nil || c.ID != "cb-main-app" || c.Path != "/x/app" {
		t.Fatalf("rename by path = %+v, %v", c, err)
	}
	// The renamed ID survives a re-sync: the path is known, so it is not re-derived.
	reg, added, err := Sync(root, []string{"/x/app"})
	if err != nil || len(added) != 0 {
		t.Fatal(added, err)
	}
	if got, _ := reg.ByPath("/x/app"); got.ID != "cb-main-app" {
		t.Errorf("after re-sync %s", got.ID)
	}

	if _, err := Add(root, "/x/new", "nope"); err == nil || !strings.Contains(err.Error(), "cb-<slug>") {
		t.Errorf("add with bad id = %v", err)
	}
	if _, err := Add(root, "/x/app", ""); err == nil {
		t.Errorf("add of a registered path should be refused")
	}
	if c, err := Add(root, "/x/new", ""); err != nil || c.ID != "cb-new" {
		t.Errorf("add = %+v, %v", c, err)
	}
}

// TestRenameRefusedWithInvestigations (drv-071): investigations live under
// <data>/<codebase-id>/ and are addressed by the ID, so a rename would orphan them.
func TestRenameRefusedWithInvestigations(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	if _, _, err := Sync(root, []string{"/x/app"}); err != nil {
		t.Fatal(err)
	}
	if err := root.EnsureTicketDir("cb-app"); err != nil {
		t.Fatal(err)
	}
	if _, err := Rename(root, "cb-app", "cb-other"); err == nil || !strings.Contains(err.Error(), "investigations") {
		t.Fatalf("rename of a codebase with investigations = %v, want a refusal naming them", err)
	}
}
