package acceptance

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Dawil/draiver/internal/audit"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/store"
)

// drv-072 — proposals (features/codebases/proposals.feature). CLI-only: each step
// shells the real binary against an isolated data root and config, with a real
// git repo as the codebase, as the drv-071 steps do. The agent's verbs run as
// agent:investigator, the human's as human:acceptance.

func init() {
	for text, fn := range map[string]StepFunc{
		"a data root with an investigation on a git repo":                         d72GivenInvestigation,
		"the agent proposes two interventions":                                    d72WhenProposeTwo,
		"a human accepts the first proposal and rejects the second with a reason": d72WhenAcceptRejectReason,
		"a human accepts the first proposal":                                      d72WhenAcceptFirst,
		"a human rejects the second proposal":                                     d72WhenRejectSecond,
		"proposal ls shows the accepted proposal and the rejection reason":        d72ThenLsReason,
		"draiver audit passes for the investigation":                              d72ThenAudit,
		"nothing outside the data root was written":                               d72ThenNothingOutside,
		"the investigation with no proposals is not Done":                         d72ThenNotDone,
		"the investigation with an unsettled proposal is not Done":                d72ThenNotDone,
		"the investigation with no proposals settled is not Done":                 d72ThenNotDone,
		"the investigation with only the revision unsettled is not Done":          d72ThenNotDone,
		"the investigation is Done":                                               d72ThenDone,
		"the agent records a null proposal":                                       d72WhenNull,
		"the agent cannot accept its own proposal":                                d72ThenAgentRefused,
		"a human accepts the null proposal":                                       d72WhenAcceptNull,
		"the agent supersedes the first proposal and withdraws the second":        d72WhenReviseWithdraw,
		"proposal ls shows the first superseded and the second withdrawn":         d72ThenLsRevised,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

const (
	d72CB     = "cb-d72app"
	d72Inv    = d72CB + "@1"
	d72Agent  = "agent:investigator"
	d72Human  = "human:acceptance"
	d72Reason = "the handbook already covers migrations"
	// Proposal seqs: #1 is the investigation's creation event, so the first
	// proposal is #2 and the second #3.
	d72First  = d72Inv + "#2"
	d72Second = d72Inv + "#3"
)

type d72World struct {
	root    store.Root
	config  string
	cfgData []byte
	repo    string
	head    string
	body    string
	outputs []string
}

func d72Get(w *World) (*d72World, error) {
	d, _ := w.get("d72").(*d72World)
	if d == nil {
		return nil, fmt.Errorf("no drv-072 investigation set up")
	}
	return d, nil
}

// d72Run shells `draiver --data <root> args...` as actor with an isolated config.
func d72Run(d *d72World, actor string, args ...string) (string, error) {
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
	cmd.Env = append(env, "DRAIVER_CONFIG="+d.config, "DRAIVER_ACTOR="+actor)
	out, err := cmd.CombinedOutput()
	d.outputs = append(d.outputs, fmt.Sprintf("$ DRAIVER_ACTOR=%s draiver %s\n%s", actor, strings.Join(args, " "), out))
	return string(out), err
}

func d72Do(d *d72World, actor string, args ...string) (string, error) {
	out, err := d72Run(d, actor, args...)
	if err != nil {
		return out, fmt.Errorf("draiver %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out, nil
}

func d72Transcript(sr *StepRun, d *d72World, name string) {
	attachText(sr, name, strings.Join(d.outputs, "\n"))
}

func d72GivenInvestigation(w *World, sr *StepRun) error {
	root := store.Root{Dir: mustTemp(w, "d72-data-")}
	cfgDir := mustTemp(w, "d72-cfg-")
	cfg := filepath.Join(cfgDir, "config.json")
	cfgData := []byte("{}\n")
	if err := os.WriteFile(cfg, cfgData, 0o644); err != nil {
		return err
	}
	repo := filepath.Join(mustTemp(w, "d72-repo-"), "d72app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		return err
	}
	if err := gitc(repo, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	if err := gitc(repo, "commit", "-q", "--allow-empty", "-m", "init"); err != nil {
		return err
	}
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	body := filepath.Join(mustTemp(w, "d72-body-"), "proposal.md")
	if err := os.WriteFile(body, []byte("Add an AGENTS.md line on migrations.\n\nWhy: D72-1 and D72-2 escalated the same question.\nEval: evals/migrations flips from failing to passing.\n"), 0o644); err != nil {
		return err
	}
	d := &d72World{root: root, config: cfg, cfgData: cfgData, repo: repo, head: strings.TrimSpace(string(head)), body: body}
	w.set("d72", d)
	_, err = d72Do(d, d72Human, "investigation", "new", repo, "--title", "Where do agents repeat themselves?")
	return err
}

func d72WhenProposeTwo(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	for i, title := range []string{"Document the migration order", "Clearer error for a missing rung"} {
		out, err := d72Do(d, d72Agent, "propose", title, "--body", d.body, "--investigation", d72Inv)
		if err != nil {
			return err
		}
		want := fmt.Sprintf("recorded proposal %s#%d: %s", d72Inv, i+2, title)
		if !strings.Contains(out, want) {
			return fmt.Errorf("propose output lacks %q:\n%s", want, out)
		}
	}
	d72Transcript(sr, d, "propose")
	return nil
}

func d72WhenAcceptRejectReason(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	if _, err := d72Do(d, d72Human, "proposal", "accept", d72First); err != nil {
		return err
	}
	if _, err := d72Do(d, d72Human, "proposal", "reject", d72Second, "--reason", d72Reason); err != nil {
		return err
	}
	d72Transcript(sr, d, "accept-reject")
	return nil
}

func d72WhenAcceptFirst(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "proposal", "accept", d72First)
	if err != nil {
		return err
	}
	// drv-073: a bare accept settles without a ticket, and says that `new
	// --from-proposal` (on an open proposal) is the one-step accept-and-create.
	if !strings.Contains(out, "accepted without a ticket") || !strings.Contains(out, "--from-proposal") {
		return fmt.Errorf("accept does not point at drv-073's `new --from-proposal`:\n%s", out)
	}
	d72Transcript(sr, d, "accept")
	return nil
}

func d72WhenRejectSecond(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "proposal", "reject", d72Second)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "is Done") {
		return fmt.Errorf("settling the last proposal did not report the investigation Done:\n%s", out)
	}
	d72Transcript(sr, d, "reject")
	return nil
}

func d72ThenLsReason(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "proposal", "ls", d72CB)
	if err != nil {
		return err
	}
	attachText(sr, "proposal-ls", out)
	for _, want := range []string{d72First, "accepted", d72Second, "rejected", "reason: " + d72Reason, "Done"} {
		if !strings.Contains(out, want) {
			return fmt.Errorf("proposal ls lacks %q:\n%s", want, out)
		}
	}
	js, err := d72Do(d, d72Human, "proposal", "ls", d72Inv, "--json")
	if err != nil {
		return err
	}
	if !strings.Contains(js, `"reason": "`+d72Reason+`"`) {
		return fmt.Errorf("proposal ls --json lacks the reason:\n%s", js)
	}
	return nil
}

func d72ThenAudit(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "audit", d72CB)
	attachText(sr, "audit", out)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "chain intact") {
		return fmt.Errorf("audit did not report an intact chain:\n%s", out)
	}
	return nil
}

// d72ThenNothingOutside checks the codebase repo and the config are untouched:
// proposals live only on the investigation's log under the data root.
func d72ThenNothingOutside(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	status, err := exec.Command("git", "-C", d.repo, "status", "--porcelain", "--untracked-files=all").Output()
	if err != nil {
		return err
	}
	head, err := exec.Command("git", "-C", d.repo, "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	branches, _ := exec.Command("git", "-C", d.repo, "branch", "--list").Output()
	cfg, err := os.ReadFile(d.config)
	if err != nil {
		return err
	}
	attachText(sr, "outside-data-root", fmt.Sprintf("repo status: %q\nrepo HEAD: %s (was %s)\nbranches:\n%s\nconfig: %q", status, strings.TrimSpace(string(head)), d.head, branches, cfg))
	switch {
	case len(strings.TrimSpace(string(status))) != 0:
		return fmt.Errorf("the codebase repo was written: %s", status)
	case strings.TrimSpace(string(head)) != d.head:
		return fmt.Errorf("the codebase repo's HEAD moved")
	case string(cfg) != string(d.cfgData):
		return fmt.Errorf("the config was written: %s", cfg)
	}
	return nil
}

func d72State(d *d72World) (project.State, error) {
	a, err := project.LoadAttempt(d.root, d72CB, "0001")
	if err != nil {
		return "", err
	}
	return a.State, nil
}

func d72ThenNotDone(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	st, err := d72State(d)
	if err != nil {
		return err
	}
	out, _ := d72Run(d, d72Human, "proposal", "ls", d72Inv)
	attachText(sr, "state", fmt.Sprintf("derived state: %s\n\n%s", st, out))
	if st == project.Done {
		return fmt.Errorf("investigation is Done, want not Done:\n%s", out)
	}
	return nil
}

func d72ThenDone(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	st, err := d72State(d)
	if err != nil {
		return err
	}
	status, _ := d72Run(d, d72Human, "status", d72CB)
	attachText(sr, "state", fmt.Sprintf("derived state: %s\n\n%s", st, status))
	if st != project.Done {
		return fmt.Errorf("investigation is %s, want Done", st)
	}
	if !strings.Contains(status, "Done: 1") {
		return fmt.Errorf("status does not count the investigation Done:\n%s", status)
	}
	if res, err := audit.VerifyAttempt(d.root, d72CB, "0001"); err != nil || !res.OK {
		return fmt.Errorf("audit: %v %s", err, res.Reason)
	}
	return nil
}

func d72WhenNull(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Agent, "propose", "--none", "--body", d.body, "--investigation", d72Inv)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "recorded null proposal "+d72First+": No intervention recommended") {
		return fmt.Errorf("propose --none output:\n%s", out)
	}
	d72Transcript(sr, d, "propose-none")
	return nil
}

func d72ThenAgentRefused(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Run(d, d72Agent, "proposal", "accept", d72First)
	attachText(sr, "agent-accept", out)
	if err == nil {
		return fmt.Errorf("an agent settled its own proposal:\n%s", out)
	}
	if !strings.Contains(out, "human's decision") {
		return fmt.Errorf("refusal does not say settling is a human's decision:\n%s", out)
	}
	return nil
}

func d72WhenAcceptNull(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "proposal", "accept", d72First)
	if err != nil {
		return err
	}
	if strings.Contains(out, "--from-proposal") {
		return fmt.Errorf("accepting a null proposal should not suggest creating a ticket:\n%s", out)
	}
	d72Transcript(sr, d, "accept-null")
	return nil
}

func d72WhenReviseWithdraw(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	if _, err := d72Do(d, d72Agent, "propose", "Document the migration order, v2", "--body", d.body, "--investigation", d72Inv, "--supersedes", "#2"); err != nil {
		return err
	}
	if _, err := d72Do(d, d72Agent, "proposal", "withdraw", d72Second, "--reason", "duplicate of v2"); err != nil {
		return err
	}
	// A withdrawn proposal can no longer be settled.
	out, err := d72Run(d, d72Human, "proposal", "accept", d72Second)
	if err == nil || !strings.Contains(out, "already withdrawn") {
		return fmt.Errorf("accepting a withdrawn proposal was not refused:\n%s", out)
	}
	d72Transcript(sr, d, "revise-withdraw")
	return nil
}

func d72ThenLsRevised(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "proposal", "ls", d72Inv)
	if err != nil {
		return err
	}
	attachText(sr, "proposal-ls", out)
	for _, want := range []string{d72First + "  superseded", d72Second + "  withdrawn", "reason: duplicate of v2", d72Inv + "#4  open"} {
		if !strings.Contains(out, want) {
			return fmt.Errorf("proposal ls lacks %q:\n%s", want, out)
		}
	}
	return nil
}
