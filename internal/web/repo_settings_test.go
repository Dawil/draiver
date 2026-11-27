package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/config"
	"github.com/Dawil/draiver/internal/store"
)

// isolateConfig points config resolution ($DRAIVER_CONFIG) at a temp file so the
// per-repo settings handler never reads or writes the operator's real
// ~/.draiver/config.json during a test. It returns the path for assertions.
func isolateConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("DRAIVER_CONFIG", path)
	return path
}

// registerCodebase registers path in the data root's codebase registry and
// returns its ID — the codebase page the repo-settings panel now lives on.
func registerCodebase(t *testing.T, root store.Root, path string) string {
	t.Helper()
	reg, _, err := codebase.Sync(root, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := reg.ByPath(path)
	if !ok {
		t.Fatalf("codebase for %s not registered", path)
	}
	return c.ID
}

// postRepoSettings posts the repo-settings form the way the panel does, same-origin.
func postRepoSettings(t *testing.T, h http.Handler, cbID, remote, branch, rung string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"remote": {remote}, "branch": {branch}, "rung": {rung}}
	req := httptest.NewRequest(http.MethodPost, "/codebases/"+cbID+"/repo-settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+req.Host)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func loadRepoSettings(t *testing.T, path, repoPath string) config.RepoSettings {
	t.Helper()
	c, err := config.Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return c.Repos[repoPath]
}

// TestRepoSettingsPanelOnCodebasePage pins the editor onto the codebase show page
// (drvweb-032), with the scope note and keyed inputs prefilled from the stored entry
// and posting to the codebase's route.
func TestRepoSettingsPanelOnCodebasePage(t *testing.T) {
	path := isolateConfig(t)
	root := seedBoard(t)
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/repo", "main")
	cb := registerCodebase(t, root, "/tmp/repo")
	rung := "integration"
	if _, err := config.SetRepoSettings(path, "/tmp/repo", config.RepoSettingsUpdate{DefaultTestRung: &rung}); err != nil {
		t.Fatal(err)
	}
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	if cb != "cb-repo" {
		t.Fatalf("registered ID = %q, want cb-repo", cb)
	}
	rr := get(t, s.Handler(), "/codebases/cb-repo")
	if rr.Code != 200 {
		t.Fatalf("GET /codebases/cb-repo = %d\n%s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	for _, want := range []string{
		`data-testid="repo-settings"`,
		`data-testid="repo-settings-scope"`,
		`data-testid="repo-settings-remote"`,
		`data-testid="repo-settings-branch"`,
		`data-testid="repo-settings-rung"`,
		`data-testid="repo-settings-review-env"`,
		`data-testid="repo-settings-overlay"`,
		`data-testid="repo-settings-overlay-dir"`,
		`hx-post="/codebases/cb-repo/repo-settings"`,
		`value="integration"`,
		`<code>/tmp/repo</code>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("codebase page panel missing %q", want)
		}
	}
}

// TestAttemptPageShowsReadOnlySummary pins that the attempt page no longer hosts
// the editor: it shows the stored values read-only and links to the codebase page.
func TestAttemptPageShowsReadOnlySummary(t *testing.T) {
	path := isolateConfig(t)
	root := seedBoard(t)
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/repo", "main")
	registerCodebase(t, root, "/tmp/repo")
	rung := "integration"
	if _, err := config.SetRepoSettings(path, "/tmp/repo", config.RepoSettingsUpdate{DefaultTestRung: &rung}); err != nil {
		t.Fatal(err)
	}
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	body := get(t, s.Handler(), "/ticket/PROJ-3/0001").Body.String()
	for _, bad := range []string{`data-testid="repo-settings-form"`, `/repo-settings"`, `name="rung"`} {
		if strings.Contains(body, bad) {
			t.Errorf("attempt page still hosts the editor: found %q", bad)
		}
	}
	for _, want := range []string{
		`data-testid="repo-settings-summary"`,
		`data-testid="repo-settings-codebase-link" href="/codebases/cb-repo"`,
		`data-testid="attempt-codebase-link" href="/codebases/cb-repo"`,
		`integration`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("attempt page missing %q", want)
		}
	}
	if pi, ri := strings.Index(body, `data-testid="provenance"`), strings.Index(body, `data-testid="repo-settings-summary"`); pi < 0 || ri < 0 || pi > ri {
		t.Errorf("summary should follow provenance (provenance@%d, summary@%d)", pi, ri)
	}
}

// TestRepoSettingsNoRepoDisablesSummary pins that an attempt with no recorded repo
// shows the disabled hint and no codebase link.
func TestRepoSettingsNoRepoDisablesSummary(t *testing.T) {
	isolateConfig(t)
	root := seedBoard(t)
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	body := get(t, s.Handler(), "/ticket/PROJ-1/0002").Body.String()
	if !strings.Contains(body, `data-testid="repo-settings-disabled"`) {
		t.Error("an attempt with no repo should show the disabled hint")
	}
	if strings.Contains(body, `data-testid="attempt-codebase-link"`) {
		t.Error("an attempt with no repo has no codebase to link to")
	}
}

// TestRepoSettingsSaveWritesGlobalConfig is the end-to-end write: the POST goes
// through the gateway into config.json (not attempt.md), and the response re-renders
// the panel with the saved values and a flash.
func TestRepoSettingsSaveWritesGlobalConfig(t *testing.T) {
	path := isolateConfig(t)
	root := seedBoard(t)
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/checkout", "main")
	cb := registerCodebase(t, root, "/tmp/checkout")
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	rr := postRepoSettings(t, h, cb, "forgejo", "trunk", "e2e")
	if rr.Code != 200 {
		t.Fatalf("POST repo-settings = %d, want 200\n%s", rr.Code, rr.Body.String())
	}
	got := loadRepoSettings(t, path, "/tmp/checkout")
	want := config.RepoSettings{DefaultRemote: "forgejo", DefaultBranch: "trunk", DefaultTestRung: "e2e"}
	if got != want {
		t.Errorf("config.json not written through the gateway: got %+v, want %+v", got, want)
	}
	body := rr.Body.String()
	for _, w := range []string{`value="forgejo"`, `value="trunk"`, `value="e2e"`, `data-testid="repo-settings-saved"`} {
		if !strings.Contains(body, w) {
			t.Errorf("save response missing %q", w)
		}
	}
}

// TestRepoSettingsSaveSharedAcrossAttempts pins that one write on the codebase page
// is observed by every attempt on the repo: the store is the one global config.
func TestRepoSettingsSaveSharedAcrossAttempts(t *testing.T) {
	isolateConfig(t)
	root := seedBoard(t)
	// Two attempts on the SAME repo path.
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/shared", "main")
	writeAttemptMeta(t, root, "PROJ-2", "0001", "/tmp/shared", "main")
	cb := registerCodebase(t, root, "/tmp/shared")
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	// Set the default remote once, on the codebase page.
	if rr := postRepoSettings(t, h, cb, "forgejo", "", ""); rr.Code != 200 {
		t.Fatalf("POST = %d\n%s", rr.Code, rr.Body.String())
	}
	// Both attempts' read-only summaries show the one write.
	for _, page := range []string{"/ticket/PROJ-3/0001", "/ticket/PROJ-2/0001"} {
		if !strings.Contains(get(t, h, page).Body.String(), `data-testid="repo-settings-summary-remote">forgejo<`) {
			t.Errorf("%s should show the shared remote", page)
		}
	}
}

// TestRepoSettingsBlankLeavesStoredUnchanged pins the prefill-diff: posting a field's
// prefilled value back is a no-op, so editing only one field never clears the others.
func TestRepoSettingsBlankLeavesStoredUnchanged(t *testing.T) {
	path := isolateConfig(t)
	root := seedBoard(t)
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/repo", "main")
	cb := registerCodebase(t, root, "/tmp/repo")
	remote, branch := "forgejo", "trunk"
	if _, err := config.SetRepoSettings(path, "/tmp/repo", config.RepoSettingsUpdate{DefaultRemote: &remote, DefaultBranch: &branch}); err != nil {
		t.Fatal(err)
	}
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	// Change only the rung; post the prefilled remote/branch back verbatim.
	if rr := postRepoSettings(t, s.Handler(), cb, "forgejo", "trunk", "integration"); rr.Code != 200 {
		t.Fatalf("POST = %d\n%s", rr.Code, rr.Body.String())
	}
	got := loadRepoSettings(t, path, "/tmp/repo")
	want := config.RepoSettings{DefaultRemote: "forgejo", DefaultBranch: "trunk", DefaultTestRung: "integration"}
	if got != want {
		t.Errorf("unchanged fields were clobbered: got %+v, want %+v", got, want)
	}
}

// TestRepoSettingsClearFallsBack pins that clearing a set field (prefill → blank)
// writes the empty string, so the resolver falls back to the global default.
func TestRepoSettingsClearFallsBack(t *testing.T) {
	path := isolateConfig(t)
	root := seedBoard(t)
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/repo", "main")
	cb := registerCodebase(t, root, "/tmp/repo")
	remote := "forgejo"
	if _, err := config.SetRepoSettings(path, "/tmp/repo", config.RepoSettingsUpdate{DefaultRemote: &remote}); err != nil {
		t.Fatal(err)
	}
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	// Clear the remote (prefill "forgejo" → submitted "").
	if rr := postRepoSettings(t, s.Handler(), cb, "", "", ""); rr.Code != 200 {
		t.Fatalf("POST = %d\n%s", rr.Code, rr.Body.String())
	}
	if got := loadRepoSettings(t, path, "/tmp/repo").DefaultRemote; got != "" {
		t.Errorf("stored remote = %q, want cleared", got)
	}
}

// TestRepoSettingsGuards covers the route's guards: cross-origin is refused, an
// unknown codebase 404s, and the old attempt-scoped route no longer exists.
func TestRepoSettingsGuards(t *testing.T) {
	isolateConfig(t)
	root := seedBoard(t)
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/repo", "main")
	cb := registerCodebase(t, root, "/tmp/repo")
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	// Cross-origin.
	form := url.Values{"remote": {"evil"}}
	req := httptest.NewRequest(http.MethodPost, "/codebases/"+cb+"/repo-settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Errorf("cross-origin POST = %d, want 403", rr.Code)
	}

	// Unknown codebase.
	if rr := postRepoSettings(t, h, "cb-nope", "x", "", ""); rr.Code != http.StatusNotFound {
		t.Errorf("unknown codebase = %d, want 404", rr.Code)
	}

	// The old attempt-scoped route is gone.
	old := httptest.NewRequest(http.MethodPost, "/ticket/PROJ-3/0001/repo-settings", strings.NewReader("remote=x"))
	old.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	oldRR := httptest.NewRecorder()
	h.ServeHTTP(oldRR, old)
	if rr := oldRR; rr.Code != http.StatusNotFound && rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("old attempt route = %d, want 404/405", rr.Code)
	}
	_ = cb
}
