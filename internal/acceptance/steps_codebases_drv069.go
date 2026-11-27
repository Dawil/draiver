package acceptance

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/store"
)

// drv-069 — the codebase entity (features/codebases/identity.feature). CLI-only:
// each step shells the real binary against an isolated data root and config.

func init() {
	for text, fn := range map[string]StepFunc{
		"a data root whose attempts record two distinct repo paths":                       d69GivenRoot,
		"I run draiver codebase ls twice":                                                 d69WhenLsTwice,
		"each distinct repo path is listed once with a cb- ID and its attempt count":      d69ThenListed,
		"both listings show the same IDs":                                                 d69ThenSameIDs,
		"I run draiver codebase show by ID and by path":                                   d69WhenShow,
		"both show the same ID, path and attempt count":                                   d69ThenShowSame,
		"I try to create a ticket named cb-x and rename a codebase to a ticket-shaped ID": d69WhenColliding,
		"both are refused with a message naming the cb- rule":                             d69ThenRefused,
		"I run draiver new on a repo path no attempt records":                             d69WhenNew,
		"codebase ls lists the new path as a codebase":                                    d69ThenNewListed,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

const (
	d69RepoA = "/srv/drv069/alpha"
	d69RepoB = "/srv/drv069/beta"
	d69RepoC = "/srv/drv069/gamma"
)

type d69World struct {
	root    store.Root
	config  string
	ls      [][]d69Row
	outputs []string
	errs    []string
}

type d69Row struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Attempts int    `json:"attempts"`
}

func d69Get(w *World) (*d69World, error) {
	d, _ := w.get("d69").(*d69World)
	if d == nil {
		return nil, fmt.Errorf("no drv-069 data root set up")
	}
	return d, nil
}

// d69Run shells `draiver --data <root> args...` with an isolated config and actor.
func d69Run(d *d69World, args ...string) (string, error) {
	bin, err := overlayBin()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(bin, append([]string{"--data", d.root.Dir}, args...)...)
	env := []string{}
	for _, e := range os.Environ() {
		if k, _, _ := strings.Cut(e, "="); k == "DRAIVER_DATA" || k == "DRAIVER_CONFIG" || k == "DRAIVER_ACTOR" || k == "DRAIVER_ATTEMPT" {
			continue
		}
		env = append(env, e)
	}
	cmd.Env = append(env, "DRAIVER_CONFIG="+d.config, "DRAIVER_ACTOR=human:acceptance")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func d69GivenRoot(w *World, sr *StepRun) error {
	root := store.Root{Dir: mustTemp(w, "d69-data-")}
	cfg := filepath.Join(mustTemp(w, "d69-cfg-"), "config.json")
	if err := os.WriteFile(cfg, []byte("{}\n"), 0o644); err != nil {
		return err
	}
	// Three attempts over two paths: alpha has two (one with a trailing slash).
	for _, s := range []struct{ ticket, repo string }{
		{"D69-1", d69RepoA}, {"D69-1", d69RepoA + "/"}, {"D69-2", d69RepoB},
	} {
		if err := root.EnsureTicketDir(s.ticket); err != nil {
			return err
		}
		if _, err := attempt.Create(root, s.ticket, attempt.New{Repo: s.repo, Actor: "agent:acceptance"}); err != nil {
			return err
		}
	}
	if _, err := os.Stat(root.CodebasesPath()); err == nil {
		return fmt.Errorf("registry exists before any codebase command ran")
	}
	w.set("d69", &d69World{root: root, config: cfg})
	return nil
}

func d69Ls(d *d69World) ([]d69Row, string, error) {
	out, err := d69Run(d, "codebase", "ls", "--json")
	if err != nil {
		return nil, out, fmt.Errorf("codebase ls: %v\n%s", err, out)
	}
	var rows []d69Row
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		return nil, out, fmt.Errorf("codebase ls --json: %v\n%s", err, out)
	}
	return rows, out, nil
}

func d69WhenLsTwice(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	for i := 0; i < 2; i++ {
		rows, _, err := d69Ls(d)
		if err != nil {
			return err
		}
		d.ls = append(d.ls, rows)
	}
	human, err := d69Run(d, "codebase", "ls")
	if err != nil {
		return fmt.Errorf("codebase ls: %v\n%s", err, human)
	}
	attachText(sr, "codebase-ls", "$ draiver codebase ls\n"+human)
	return nil
}

func d69ThenListed(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	want := []d69Row{{"cb-alpha", d69RepoA, 2}, {"cb-beta", d69RepoB, 1}}
	got := d.ls[0]
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		return fmt.Errorf("codebase ls = %+v, want %+v", got, want)
	}
	return nil
}

func d69ThenSameIDs(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	a, b := d.ls[0], d.ls[1]
	if len(a) != len(b) {
		return fmt.Errorf("listings differ in length: %+v vs %+v", a, b)
	}
	for i := range a {
		if a[i] != b[i] {
			return fmt.Errorf("listings differ: %+v vs %+v", a, b)
		}
	}
	reg, err := os.ReadFile(d.root.CodebasesPath())
	if err != nil {
		return fmt.Errorf("registry not stored: %w", err)
	}
	attachText(sr, "codebases.json", string(reg))
	return nil
}

func d69WhenShow(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	for _, arg := range []string{"cb-alpha", d69RepoA} {
		out, err := d69Run(d, "codebase", "show", arg)
		if err != nil {
			return fmt.Errorf("codebase show %s: %v\n%s", arg, err, out)
		}
		d.outputs = append(d.outputs, out)
		attachText(sr, "codebase-show", "$ draiver codebase show "+arg+"\n"+out)
	}
	return nil
}

func d69ThenShowSame(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	want := fmt.Sprintf("id:       cb-alpha\npath:     %s\nattempts: 2\n", d69RepoA)
	for _, out := range d.outputs {
		if out != want {
			return fmt.Errorf("codebase show printed:\n%s\nwant:\n%s", out, want)
		}
	}
	return nil
}

func d69WhenColliding(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	var evidence strings.Builder
	for _, args := range [][]string{
		{"new", "cb-x", "--title", "Colliding", "--repo", d69RepoA, "--base", "main"},
		{"codebase", "rename", "/srv/drv069/alpha", "D69-1"},
	} {
		out, err := d69Run(d, args...)
		if err == nil {
			return fmt.Errorf("draiver %s succeeded, want refusal:\n%s", strings.Join(args, " "), out)
		}
		d.errs = append(d.errs, out)
		fmt.Fprintf(&evidence, "$ draiver %s\n%s\n", strings.Join(args, " "), out)
	}
	attachText(sr, "refusals", evidence.String())
	return nil
}

func d69ThenRefused(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	for _, out := range d.errs {
		if !strings.Contains(out, "cb-<slug>") || !strings.Contains(out, "reserved") {
			return fmt.Errorf("refusal does not name the rule:\n%s", out)
		}
	}
	if d.root.Exists("cb-x") {
		return fmt.Errorf("refused `new cb-x` still wrote a ticket dir")
	}
	return nil
}

func d69WhenNew(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	out, err := d69Run(d, "new", "D69-3", "--title", "Gamma", "--repo", d69RepoC, "--base", "main")
	if err != nil {
		return fmt.Errorf("draiver new: %v\n%s", err, out)
	}
	if !strings.Contains(out, "registered codebase cb-gamma for "+d69RepoC) {
		return fmt.Errorf("draiver new did not report the registration:\n%s", out)
	}
	attachText(sr, "draiver-new", "$ draiver new D69-3 --repo "+d69RepoC+"\n"+out)
	return nil
}

func d69ThenNewListed(w *World, sr *StepRun) error {
	d, err := d69Get(w)
	if err != nil {
		return err
	}
	rows, out, err := d69Ls(d)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID == "cb-gamma" && r.Path == d69RepoC && r.Attempts == 1 {
			attachText(sr, "codebase-ls", out)
			return nil
		}
	}
	return fmt.Errorf("new codebase not listed: %+v", rows)
}
