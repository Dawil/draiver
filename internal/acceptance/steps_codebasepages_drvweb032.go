package acceptance

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/config"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// drvweb-032: codebase list and show pages, and the repo-settings panel's move
// from the attempt page to the codebase page. The fixture is a live board over a
// data root with three attempts: two on an "alpha" repo path (one landed in Done)
// and one on "beta". Config is isolated through DRAIVER_CONFIG, restored on teardown.

const (
	w32AlphaTicket = "W32-ALPHA"
	w32AlphaDone   = "W32-LANDED"
	w32BetaTicket  = "W32-BETA"
	w32Alpha       = "cb-alpha"
	w32Beta        = "cb-beta"
)

type w32Fixture struct {
	alpha, beta string // repo paths
	config      string
	lastPost    string // body of the last repo-settings POST
}

func init() {
	for text, fn := range map[string]StepFunc{
		"a board with attempts on the alpha and beta codebases":                                       w32GivenBoard,
		"the board links to the codebases page":                                                       w32ThenBoardLinks,
		"the codebases page lists alpha and beta with attempt counts, landed counts and latest dates": w32ThenList,
		"the alpha codebase page shows the repo-settings editor, its attempts and the empty slots":    w32ThenShow,
		"I save remote, branch, rung, review env, overlay and overlay_dir on the alpha codebase page": w32WhenSave,
		"the response flashes Saved and the config holds every value, overlay_dir globally":           w32ThenSaved,
		"the alpha codebase page prefills the saved values":                                           w32ThenPrefilled,
		"the alpha attempt page has no repo-settings editor and links to the alpha codebase page":     w32ThenAttemptPage,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

func w32Get(w *World) (*w32Fixture, error) {
	f, _ := w.get("w32").(*w32Fixture)
	if f == nil {
		return nil, fmt.Errorf("no drvweb-032 fixture in scope")
	}
	return f, nil
}

func w32GivenBoard(w *World, sr *StepRun) error {
	repos := mustTemp(w, "acc-w32-repos-")
	f := &w32Fixture{
		alpha:  filepath.Join(repos, "alpha"),
		beta:   filepath.Join(repos, "beta"),
		config: filepath.Join(mustTemp(w, "acc-w32-cfg-"), "config.json"),
	}
	old, had := os.LookupEnv("DRAIVER_CONFIG")
	if err := os.Setenv("DRAIVER_CONFIG", f.config); err != nil {
		return err
	}
	w.defer_(func() {
		if had {
			os.Setenv("DRAIVER_CONFIG", old)
		} else {
			os.Unsetenv("DRAIVER_CONFIG")
		}
	})
	// A stored rung on alpha, so the read-only summary has something to show.
	rung := "unit"
	if _, err := config.SetRepoSettings(f.config, f.alpha, config.RepoSettingsUpdate{DefaultTestRung: &rung}); err != nil {
		return err
	}
	b, err := seedLedgerBoard(w, func(root store.Root, _ string) error {
		for _, t := range []struct{ ticket, repo string }{
			{w32AlphaTicket, f.alpha}, {w32AlphaDone, f.alpha}, {w32BetaTicket, f.beta},
		} {
			if err := addTypedTicket(root, t.repo, t.ticket, ""); err != nil {
				return err
			}
		}
		if _, err := ticketlog.Append(root, w32AlphaDone, cbAtt, event.Event{Type: "done", Actor: "human:acceptance", Body: "landed"}); err != nil {
			return err
		}
		// Register both paths, as `draiver new` does for a new repo path (drv-069).
		_, _, err := codebase.Sync(root, []string{f.alpha, f.beta})
		return err
	})
	if err != nil {
		return err
	}
	w.set("board", b)
	w.set("w32", f)
	return nil
}

func w32ThenBoardLinks(w *World, sr *StepRun) error {
	html, err := getHTML(w, "/")
	if err != nil {
		return err
	}
	if !strings.Contains(html, `data-testid="codebases-link" href="/codebases"`) {
		return fmt.Errorf("the board has no Codebases nav entry")
	}
	return nil
}

func w32Row(html, id string) (string, error) {
	i := strings.Index(html, `data-testid="codebase-row-`+id+`"`)
	if i < 0 {
		return "", fmt.Errorf("the codebases page has no row for %s", id)
	}
	j := strings.Index(html[i:], "</tr>")
	return html[i : i+j], nil
}

func w32ThenList(w *World, sr *StepRun) error {
	f, err := w32Get(w)
	if err != nil {
		return err
	}
	html, err := getHTML(w, "/codebases")
	if err != nil {
		return err
	}
	for _, c := range []struct {
		id, path, attempts, landed string
	}{{w32Alpha, f.alpha, "2", "1"}, {w32Beta, f.beta, "1", "0"}} {
		row, err := w32Row(html, c.id)
		if err != nil {
			return err
		}
		for _, want := range []string{
			`href="/codebases/` + c.id + `"`, c.path,
			`data-testid="codebase-attempts">` + c.attempts + `<`,
			`data-testid="codebase-landed">` + c.landed + `<`,
			`<time datetime="`,
		} {
			if !strings.Contains(row, want) {
				return fmt.Errorf("%s row missing %q:\n%s", c.id, want, row)
			}
		}
	}
	return shoot(w, sr, "/codebases", "codebase-list", true, `[data-testid="codebase-table"]`, "")
}

func w32ThenShow(w *World, sr *StepRun) error {
	html, err := getHTML(w, "/codebases/"+w32Alpha)
	if err != nil {
		return err
	}
	for _, want := range []string{
		`data-testid="repo-settings-form"`,
		`hx-post="/codebases/` + w32Alpha + `/repo-settings"`,
		`data-testid="repo-settings-overlay-dir"`,
		`value="unit"`,
		`data-testid="codebase-attempt-` + w32AlphaTicket + `-` + cbAtt + `"`,
		`data-testid="codebase-attempt-` + w32AlphaDone + `-` + cbAtt + `"`,
		`href="/ticket/` + w32AlphaTicket + `/` + cbAtt + `"`,
		`data-testid="codebase-slot-touch-rate"`,
		`data-testid="codebase-slot-investigations"`,
	} {
		if !strings.Contains(html, want) {
			return fmt.Errorf("the alpha codebase page is missing %q", want)
		}
	}
	if strings.Contains(html, `codebase-attempt-`+w32BetaTicket) {
		return fmt.Errorf("the alpha codebase page lists beta's attempt")
	}
	return shoot(w, sr, "/codebases/"+w32Alpha, "codebase-show", true, `[data-testid="repo-settings-form"]`, "")
}

func w32WhenSave(w *World, sr *StepRun) error {
	f, err := w32Get(w)
	if err != nil {
		return err
	}
	b, err := currentBoard(w)
	if err != nil {
		return err
	}
	// The form the panel posts: every field, here all changed.
	form := url.Values{
		"remote": {"forgejo"}, "branch": {"trunk"}, "rung": {"acceptance"},
		"review_env": {"review"}, "overlay": {"/srv/overlays/alpha"}, "overlay_dir": {"/srv/overlays"},
	}
	req, err := http.NewRequest(http.MethodPost, b.url("/codebases/"+w32Alpha+"/repo-settings"), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", b.srv.URL)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("POST repo-settings = %d: %s", resp.StatusCode, body)
	}
	f.lastPost = string(body)
	attachText(sr, "repo-settings-save-response", f.lastPost)
	return nil
}

func w32ThenSaved(w *World, sr *StepRun) error {
	f, err := w32Get(w)
	if err != nil {
		return err
	}
	if !strings.Contains(f.lastPost, `data-testid="repo-settings-saved"`) {
		return fmt.Errorf("the save response has no Saved flash:\n%s", f.lastPost)
	}
	cfg, err := config.Load(f.config)
	if err != nil {
		return err
	}
	got := cfg.Repos[f.alpha]
	want := config.RepoSettings{DefaultRemote: "forgejo", DefaultBranch: "trunk", DefaultTestRung: "acceptance",
		ReviewEnvironment: "review", Overlay: "/srv/overlays/alpha"}
	if got != want {
		return fmt.Errorf("config repos[%s] = %+v, want %+v", f.alpha, got, want)
	}
	if cfg.OverlayDir != "/srv/overlays" {
		return fmt.Errorf("global overlay_dir = %q, want /srv/overlays", cfg.OverlayDir)
	}
	if _, ok := cfg.Repos[f.beta]; ok {
		return fmt.Errorf("saving alpha wrote settings for beta")
	}
	raw, err := os.ReadFile(f.config)
	if err != nil {
		return err
	}
	attachText(sr, "config.json", string(raw))
	return nil
}

func w32ThenPrefilled(w *World, sr *StepRun) error {
	html, err := getHTML(w, "/codebases/"+w32Alpha)
	if err != nil {
		return err
	}
	for _, v := range []string{"forgejo", "trunk", "acceptance", "review", "/srv/overlays/alpha", "/srv/overlays"} {
		if !strings.Contains(html, `value="`+v+`"`) {
			return fmt.Errorf("the alpha codebase page does not prefill %q", v)
		}
	}
	return shoot(w, sr, "/codebases/"+w32Alpha, "codebase-settings-saved", true, `[data-testid="repo-settings-form"]`, "")
}

func w32ThenAttemptPage(w *World, sr *StepRun) error {
	path := "/ticket/" + w32AlphaTicket + "/" + cbAtt
	html, err := getHTML(w, path)
	if err != nil {
		return err
	}
	for _, bad := range []string{`data-testid="repo-settings-form"`, `/repo-settings"`} {
		if strings.Contains(html, bad) {
			return fmt.Errorf("the attempt page still hosts the repo-settings editor (%q)", bad)
		}
	}
	for _, want := range []string{
		`data-testid="repo-settings-summary"`,
		`data-testid="repo-settings-summary-rung">unit<`,
		`data-testid="repo-settings-codebase-link" href="/codebases/` + w32Alpha + `"`,
		`data-testid="attempt-codebase-link" href="/codebases/` + w32Alpha + `"`,
	} {
		if !strings.Contains(html, want) {
			return fmt.Errorf("the attempt page is missing %q", want)
		}
	}
	return shoot(w, sr, path, "attempt-repo-settings-summary", true,
		`[data-testid="attempt-tab-provenance"]`, `[data-testid="attempt-tab-provenance"]`)
}
