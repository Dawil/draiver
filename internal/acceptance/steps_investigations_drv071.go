package acceptance

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/store"
)

// drv-071 — investigations (features/codebases/investigations.feature). CLI-only:
// each step shells the real binary against an isolated data root and config, with
// a real git repo as the codebase (investigation new resolves its base branch and
// metrics snapshot from git).

func init() {
	for text, fn := range map[string]StepFunc{
		"a data root with a ticket attempt on a git repo":                                    d71GivenRoot,
		"I run draiver investigation new on the repo path and then on its codebase ID":       d71WhenTwo,
		"the investigations are the codebase ID at 1 and at 2":                               d71ThenNumbered,
		"draiver audit passes for the codebase ID":                                           d71ThenAudit,
		"I run draiver investigation new with a title and a spec file":                       d71WhenFramed,
		"recalling the investigation's first event shows the framing and a metrics snapshot": d71ThenFraming,
		"the event's artefact holds the codebase metrics report":                             d71ThenArtefact,
		"metrics for the codebase select only the ticket's attempt":                          d71ThenMetrics,
		"the ticket still loads as an ordinary ticket":                                       d71ThenTicketType,
		"attempt new on the codebase ID is refused in favour of investigation new":           d71ThenAttemptNewRefused,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

const (
	d71Ticket   = "D71-1"
	d71CB       = "cb-d71app"
	d71Title    = "Why do agents keep re-asking about migrations?"
	d71SpecBody = "Focus on the escalations resolved with the same answer."
)

type d71World struct {
	root    store.Root
	config  string
	repo    string
	outputs []string
}

func d71Get(w *World) (*d71World, error) {
	d, _ := w.get("d71").(*d71World)
	if d == nil {
		return nil, fmt.Errorf("no drv-071 data root set up")
	}
	return d, nil
}

// d71Run shells `draiver --data <root> args...` with an isolated config and actor.
func d71Run(d *d71World, args ...string) (string, error) {
	bin, err := overlayBin()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(bin, append([]string{"--data", d.root.Dir}, args...)...)
	env := []string{}
	for _, e := range os.Environ() {
		if k, _, _ := strings.Cut(e, "="); strings.HasPrefix(k, "DRAIVER_") {
			continue
		}
		env = append(env, e)
	}
	cmd.Env = append(env, "DRAIVER_CONFIG="+d.config, "DRAIVER_ACTOR=human:acceptance")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// d71Do runs a command that must succeed and records its transcript.
func d71Do(d *d71World, args ...string) (string, error) {
	out, err := d71Run(d, args...)
	d.outputs = append(d.outputs, "$ draiver "+strings.Join(args, " ")+"\n"+out)
	if err != nil {
		return out, fmt.Errorf("draiver %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out, nil
}

func d71GivenRoot(w *World, sr *StepRun) error {
	root := store.Root{Dir: mustTemp(w, "d71-data-")}
	cfg := filepath.Join(mustTemp(w, "d71-cfg-"), "config.json")
	if err := os.WriteFile(cfg, []byte("{}\n"), 0o644); err != nil {
		return err
	}
	repo := filepath.Join(mustTemp(w, "d71-repo-"), "d71app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		return err
	}
	if err := gitc(repo, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	if err := gitc(repo, "commit", "-q", "--allow-empty", "-m", "init"); err != nil {
		return err
	}
	d := &d71World{root: root, config: cfg, repo: repo}
	w.set("d71", d)
	_, err := d71Do(d, "new", d71Ticket, "--title", "ordinary ticket", "--repo", repo)
	return err
}

func d71WhenTwo(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	if _, err := d71Do(d, "investigation", "new", d.repo); err != nil {
		return err
	}
	if _, err := d71Do(d, "investigation", "new", d71CB); err != nil {
		return err
	}
	attachText(sr, "investigation-new", strings.Join(d.outputs, "\n"))
	return nil
}

func d71ThenNumbered(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	all := strings.Join(d.outputs, "\n")
	for _, want := range []string{"created investigation " + d71CB + "@1 ", "created investigation " + d71CB + "@2 "} {
		if !strings.Contains(all, want) {
			return fmt.Errorf("output lacks %q:\n%s", want, all)
		}
	}
	// The short address resolves: brief on <cb-id>@2 names attempt 0002.
	out, err := d71Do(d, "brief", d71CB+"@2")
	if err != nil {
		return err
	}
	attachText(sr, "brief-cb@2", out)
	if !strings.Contains(out, "attempt 0002") || !strings.Contains(out, "Investigation "+d71CB+"@2 started") {
		return fmt.Errorf("brief %s@2 does not show investigation 2:\n%s", d71CB, out)
	}
	return nil
}

func d71ThenAudit(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	out, err := d71Do(d, "audit", d71CB)
	attachText(sr, "audit", out)
	if err != nil {
		return err
	}
	for _, want := range []string{"OK   " + d71CB + "/0001", "OK   " + d71CB + "/0002"} {
		if !strings.Contains(out, want) {
			return fmt.Errorf("audit lacks %q:\n%s", want, out)
		}
	}
	return nil
}

func d71WhenFramed(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	spec := filepath.Join(mustTemp(w, "d71-spec-"), "framing.md")
	if err := os.WriteFile(spec, []byte(d71SpecBody+"\n"), 0o644); err != nil {
		return err
	}
	out, err := d71Do(d, "investigation", "new", d.repo, "--title", d71Title, "--spec", spec)
	attachText(sr, "investigation-new", out)
	return err
}

func d71ThenFraming(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	out, err := d71Do(d, "recall", d71CB+"@1", "1")
	attachText(sr, "recall-creation-event", out)
	if err != nil {
		return err
	}
	for _, want := range []string{
		"#1 created",
		"Investigation " + d71CB + "@1 started: " + d71Title,
		d71SpecBody,
		"## Metrics snapshot",
		"Touch rate: not available",
		"`draiver metrics --codebase`: 0 finished attempt(s) on the codebase",
		"1 running excluded",
		"metrics-snapshot.json",
	} {
		if !strings.Contains(out, want) {
			return fmt.Errorf("creation event lacks %q:\n%s", want, out)
		}
	}
	return nil
}

func d71ThenArtefact(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(d.root.ArtefactsDir(d71CB, "0001"), "metrics-snapshot.json"))
	if err != nil {
		return err
	}
	attachText(sr, "metrics-snapshot.json", string(data))
	var snap struct {
		Codebase struct{ ID, Path string }
		Metrics  *struct {
			Mode            string `json:"mode"`
			Total           int    `json:"total"`
			ExcludedRunning int    `json:"excluded_running"`
		} `json:"metrics"`
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}
	if snap.Codebase.ID != d71CB || snap.Metrics == nil || snap.Metrics.Mode != "stored" {
		return fmt.Errorf("snapshot does not carry the stored codebase report: %s", data)
	}
	// The ticket's attempt is still running, so the report excludes it rather than
	// counting the investigation itself.
	if snap.Metrics.Total+snap.Metrics.ExcludedRunning != 1 {
		return fmt.Errorf("snapshot selected %d+%d attempts, want only the ticket's one", snap.Metrics.Total, snap.Metrics.ExcludedRunning)
	}
	return nil
}

func d71ThenMetrics(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	out, err := d71Do(d, "metrics", "--codebase", d.repo, "--include-running", "--json")
	attachText(sr, "metrics-codebase", out)
	if err != nil {
		return err
	}
	var rep struct {
		Rows []struct {
			Ticket string `json:"ticket"`
		} `json:"rows"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		return fmt.Errorf("metrics --json: %v\n%s", err, out)
	}
	if len(rep.Rows) != 1 || rep.Rows[0].Ticket != d71Ticket {
		return fmt.Errorf("metrics --codebase rows = %+v, want only %s (investigations are not ticket work)", rep.Rows, d71Ticket)
	}
	return nil
}

func d71ThenTicketType(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	all, err := project.LoadAll(d.root)
	if err != nil {
		return err
	}
	var lines []string
	for _, a := range all {
		lines = append(lines, fmt.Sprintf("%s@%s type=%s state=%s", a.Ticket, a.ID, a.Type, a.State))
		switch a.Ticket {
		case d71Ticket:
			if a.Type != project.TypeTicket || a.State != project.Running {
				return fmt.Errorf("%s loaded as type %q state %q, want an ordinary Running ticket", a.Ticket, a.Type, a.State)
			}
		case d71CB:
			if a.Type != project.TypeInvestigation {
				return fmt.Errorf("%s@%s loaded as type %q, want investigation", a.Ticket, a.ID, a.Type)
			}
		}
	}
	attachText(sr, "loaded-attempts", strings.Join(lines, "\n"))
	if len(all) != 3 {
		return fmt.Errorf("loaded %d attempts, want 3 (one ticket, two investigations):\n%s", len(all), strings.Join(lines, "\n"))
	}
	return nil
}

func d71ThenAttemptNewRefused(w *World, sr *StepRun) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	out, err := d71Run(d, "attempt", "new", d71CB, "--repo", d.repo)
	attachText(sr, "attempt-new-refused", "$ draiver attempt new "+d71CB+"\n"+out)
	if err == nil {
		return fmt.Errorf("attempt new on an investigation container succeeded:\n%s", out)
	}
	if !strings.Contains(out, "draiver investigation new "+d71CB) {
		return fmt.Errorf("refusal does not point at investigation new:\n%s", out)
	}
	return nil
}
