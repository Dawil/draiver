package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCodebaseCLI covers drv-069 end to end through the CLI: auto-registration
// from attempts and config, determinism, show by id/path, the reserved prefix.
func TestCodebaseCLI(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"repos": {"/srv/configured": {"default_branch": "main"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRAIVER_CONFIG", cfg)
	data := filepath.Join(dir, "data")

	out, code, err := runE(t, "--data", data, "--actor", "human:test", "new", "T-1", "--title", "One", "--repo", "/srv/app", "--base", "main")
	if code != 0 {
		t.Fatalf("new: %v %s", err, out)
	}
	if !strings.Contains(out, "registered codebase cb-app for /srv/app") {
		t.Errorf("new did not report registering the codebase:\n%s", out)
	}
	if _, code := run(t, "--data", data, "--actor", "human:test", "attempt", "new", "T-1", "--repo", "/srv/app", "--base", "main"); code != 0 {
		t.Fatal("attempt new failed")
	}

	var first, second []codebaseView
	for _, dst := range []*[]codebaseView{&first, &second} {
		out, code := run(t, "--data", data, "codebase", "ls", "--json")
		if code != 0 {
			t.Fatalf("codebase ls: %s", out)
		}
		if err := json.Unmarshal([]byte(out), dst); err != nil {
			t.Fatalf("ls --json: %v\n%s", err, out)
		}
	}
	want := []codebaseView{{ID: "cb-app", Path: "/srv/app", Attempts: 2}, {ID: "cb-configured", Path: "/srv/configured", Attempts: 0}}
	if len(first) != 2 || first[0] != want[0] || first[1] != want[1] {
		t.Errorf("ls = %+v, want %+v", first, want)
	}
	if len(second) != len(first) || second[0] != first[0] || second[1] != first[1] {
		t.Errorf("second ls differs: %+v vs %+v", second, first)
	}

	for _, arg := range []string{"cb-app", "/srv/app", "/srv/app/"} {
		out, code := run(t, "--data", data, "codebase", "show", arg)
		if code != 0 || !strings.Contains(out, "id:       cb-app") || !strings.Contains(out, "attempts: 2") {
			t.Errorf("show %s:\n%s", arg, out)
		}
	}

	_, code, err = runE(t, "--data", data, "--actor", "human:test", "new", "cb-x", "--title", "X", "--repo", "/srv/app", "--base", "main")
	if code == 0 || err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("new cb-x should be refused naming the rule, got %v", err)
	}
	_, code, err = runE(t, "--data", data, "codebase", "rename", "cb-app", "T-1")
	if code == 0 || err == nil || !strings.Contains(err.Error(), "cb-<slug>") {
		t.Errorf("rename to T-1 should be refused naming the rule, got %v", err)
	}
	if out, code := run(t, "--data", data, "codebase", "rename", "/srv/app", "cb-main"); code != 0 || !strings.Contains(out, "is now cb-main") {
		t.Errorf("rename: %s", out)
	}
}
