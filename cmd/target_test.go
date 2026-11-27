package cmd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/session"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/worktree"
)

// investigationFixture builds a data root holding ticket PROJ-1 (attempt 0001) and
// two investigations on a real git repo, <cb>@1 and <cb>@2 (drvctl-063). It returns
// the data dir, the repo and the codebase ID.
func investigationFixture(t *testing.T) (dir, repo, cb string) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	repo = t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	dir = t.TempDir()
	if out, code := run(t, "--data", dir, "--actor", "human:test", "new", "PROJ-1", "--title", "T", "--repo", repo); code != 0 {
		t.Fatalf("new exited %d: %s", code, out)
	}
	re := regexp.MustCompile(`created investigation (cb-[a-z0-9-]+)@(\d+)`)
	for want := 1; want <= 2; want++ {
		out, code := run(t, "--data", dir, "--actor", "human:test", "investigation", "new", repo)
		if code != 0 {
			t.Fatalf("investigation new exited %d: %s", code, out)
		}
		m := re.FindStringSubmatch(out)
		if m == nil || m[2] != strconv.Itoa(want) {
			t.Fatalf("unexpected investigation new output:\n%s", out)
		}
		cb = m[1]
	}
	return dir, repo, cb
}

// TestResolveTargetInvestigation covers drvctl-063's resolution rules: a codebase
// ID addresses its investigations as a ticket addresses its attempts (bare → the
// latest), ticket targets resolve exactly as before, and an unknown, malformed or
// investigation-less target is refused naming both forms.
func TestResolveTargetInvestigation(t *testing.T) {
	dir, _, cb := investigationFixture(t)
	resetForRun(t)
	root := store.Root{Dir: dir}

	ok := map[string][2]string{
		cb:            {cb, "0002"}, // bare codebase ID → latest investigation
		cb + "@1":     {cb, "0001"},
		cb + "@2":     {cb, "0002"},
		cb + "@0001":  {cb, "0001"},
		"PROJ-1":      {"PROJ-1", "0001"}, // ticket targets unchanged
		"PROJ-1@0001": {"PROJ-1", "0001"},
		"PROJ-1@1":    {"PROJ-1", "0001"},
	}
	for arg, want := range ok {
		ticket, att, err := resolveTarget(root, arg)
		if err != nil {
			t.Errorf("resolveTarget(%q): %v", arg, err)
			continue
		}
		if ticket != want[0] || att != want[1] {
			t.Errorf("resolveTarget(%q) = %s/%s, want %s/%s", arg, ticket, att, want[0], want[1])
		}
	}

	t.Run("bare codebase honours DRAIVER_ATTEMPT like a bare ticket", func(t *testing.T) {
		t.Setenv("DRAIVER_ATTEMPT", "0001")
		if ticket, att, err := resolveTarget(root, cb); err != nil || ticket != cb || att != "0001" {
			t.Fatalf("got %s/%s err=%v, want %s/0001", ticket, att, err, cb)
		}
	})

	bothForms := []string{"<ticket>[@attempt]", "<codebase-id>[@n]"}
	refused := map[string][]string{
		"NOPE-9":      bothForms,
		"cb-nope":     append([]string{"codebase \"cb-nope\" not found"}, bothForms...),
		"cb-nope@1":   append([]string{"codebase \"cb-nope\" not found"}, bothForms...),
		cb + "@":      append([]string{"malformed"}, bothForms...),
		"@1":          append([]string{"malformed"}, bothForms...),
		"PROJ-1@1@2":  append([]string{"malformed"}, bothForms...),
		cb + "@9":     {"investigation " + cb + "@9 not found", cb + "@1, " + cb + "@2"},
		"PROJ-1@9999": {"attempt PROJ-1/9999 not found"},
	}
	for arg, wants := range refused {
		_, _, err := resolveTarget(root, arg)
		if err == nil {
			t.Errorf("resolveTarget(%q): expected an error", arg)
			continue
		}
		for _, w := range wants {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("resolveTarget(%q) error %q does not contain %q", arg, err, w)
			}
		}
	}

	t.Run("registered codebase with no investigations", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "other")
		if err := os.MkdirAll(other, 0o755); err != nil {
			t.Fatal(err)
		}
		out, code := run(t, "--data", dir, "codebase", "add", other)
		if code != 0 {
			t.Fatalf("codebase add exited %d: %s", code, out)
		}
		_, _, err := resolveTarget(root, "cb-other")
		if err == nil || !strings.Contains(err.Error(), "has no investigations") || !strings.Contains(err.Error(), "draiver investigation new cb-other") {
			t.Fatalf("want a has-no-investigations refusal naming `investigation new`, got %v", err)
		}
	})
}

// TestCtlVerbsAcceptInvestigation drives ctl status/logs/stop/start, fork and the
// agent-side verbs end to end on an investigation target (drvctl-063).
func TestCtlVerbsAcceptInvestigation(t *testing.T) {
	dir, repo, cb := investigationFixture(t)
	root := store.Root{Dir: dir}
	t.Setenv("HOME", t.TempDir()) // no stray config or controller from the real home

	t.Run("ctl status", func(t *testing.T) {
		out, code := run(t, "--data", dir, "ctl", "status", cb+"@1")
		if code != 0 || !strings.Contains(out, cb+"/0001") || strings.Contains(out, cb+"/0002") {
			t.Fatalf("ctl status %s@1 exited %d:\n%s", cb, code, out)
		}
		out, code = run(t, "--data", dir, "ctl", "status", cb)
		if code != 0 || !strings.Contains(out, cb+"/0002") || strings.Contains(out, cb+"/0001") {
			t.Fatalf("ctl status %s (bare → latest) exited %d:\n%s", cb, code, out)
		}
	})

	t.Run("ctl logs", func(t *testing.T) {
		p := root.SessionStreamPath(cb, "0001")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		line := `{"type":"assistant","session_id":"s","message":{"role":"assistant","content":[{"type":"text","text":"Investigating the repo."}]}}`
		if err := os.WriteFile(p, []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, code := run(t, "--data", dir, "ctl", "logs", cb+"@1")
		if code != 0 || !strings.Contains(out, "Investigating the repo.") {
			t.Fatalf("ctl logs %s@1 exited %d:\n%s", cb, code, out)
		}
	})

	t.Run("ctl stop", func(t *testing.T) {
		out, code := run(t, "--data", dir, "--actor", "human:test", "ctl", "stop", cb+"@1")
		if code != 0 || !strings.Contains(out, cb+"/0001 already stopped") {
			t.Fatalf("ctl stop %s@1 exited %d:\n%s", cb, code, out)
		}
	})

	t.Run("ctl start resolves, then needs a running ctl up", func(t *testing.T) {
		out, code, err := runE(t, "--data", dir, "--actor", "human:test", "ctl", "start", cb+"@1")
		if code == 0 {
			t.Fatalf("ctl start with no ctl up should fail:\n%s", out)
		}
		if msg := errString(err) + out; !strings.Contains(msg, "no running `ctl up`") {
			t.Fatalf("ctl start %s@1 : want the no-ctl-up refusal after resolving, got: %s", cb, msg)
		}
		out, code, err = runE(t, "--data", dir, "--actor", "human:test", "ctl", "start", cb+"@1", "--new-attempt")
		if code == 0 || !strings.Contains(errString(err)+out, "draiver investigation new "+cb) {
			t.Fatalf("ctl start --new-attempt on an investigation should be refused: %v\n%s", err, out)
		}
	})

	t.Run("fork", func(t *testing.T) {
		wm, err := worktree.NewManager(repo)
		if err != nil {
			t.Fatal(err)
		}
		key := worktree.Key{Ticket: cb, Attempt: "0001"}
		wt, err := wm.Create(context.Background(), worktree.Spec{Key: key})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { wm.Remove(context.Background(), key, worktree.RemoveOptions{Force: true}) })
		writeInvestigationSession(t, root, cb, "0001", session.Identity{Adapter: "claude-code", SessionID: "inv-1", Worktree: wt.Path})
		out, code, err := runE(t, "--data", dir, "fork", cb+"@1", "--print")
		if code != 0 {
			t.Fatalf("fork %s@1 exited %d: %v\n%s", cb, code, err, out)
		}
		if !strings.Contains(out, "cwd: "+wt.Path+"\n") || !strings.Contains(out, "claude --resume inv-1 --fork-session --permission-mode plan") {
			t.Fatalf("unexpected fork output:\n%s", out)
		}
	})

	t.Run("agent verbs", func(t *testing.T) {
		agent := []string{"--data", dir, "--actor", "agent:claude-code"}
		if out, code := run(t, append(agent, "log", cb+"@1", "--type", "note", "Looked at the escalations.")...); code != 0 || !strings.Contains(out, "on "+cb+"/0001") {
			t.Fatalf("log exited %d:\n%s", code, out)
		}
		out, code := run(t, append(agent, "escalate", cb+"@1", "Which proposal first?")...)
		if code != ExitEscalated || !strings.Contains(out, "draiver resolve "+cb+" ") {
			t.Fatalf("escalate exited %d:\n%s", code, out)
		}
		if out, code := run(t, append(agent, "brief", cb+"@1")...); code != 0 || !strings.Contains(out, "Which proposal first?") {
			t.Fatalf("brief exited %d:\n%s", code, out)
		}
		if out, code := run(t, append(agent, "messages", cb+"@1")...); code != 0 || strings.Contains(out, "not found") {
			t.Fatalf("messages exited %d:\n%s", code, out)
		}
		// park resolves the target, then refuses for want of a wake source.
		out, code, err := runE(t, append(agent, "park", cb+"@1")...)
		if code == 0 || !strings.Contains(errString(err)+out, "park refused: "+cb+"/0001") {
			t.Fatalf("park %s@1: want the no-wake-source refusal, got %d %v\n%s", cb, code, err, out)
		}
		// With --attempt (as with $DRAIVER_ATTEMPT, which run() clears) a bare codebase
		// ID targets that investigation rather than the latest.
		if out, code := run(t, append(agent, "--attempt", "0001", "log", cb, "--type", "note", "via flag")...); code != 0 || !strings.Contains(out, "on "+cb+"/0001") {
			t.Fatalf("log under DRAIVER_ATTEMPT exited %d:\n%s", code, out)
		}
	})
}

func writeInvestigationSession(t *testing.T, root store.Root, ticket, att string, id session.Identity) {
	t.Helper()
	if err := root.EnsureSessionDir(ticket, att); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root.SessionMetaPath(ticket, att), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
