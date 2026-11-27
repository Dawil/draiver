package acceptance

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Dawil/draiver/internal/pyramid"
)

// steps_select_drv074.go realises drv-074's acceptance criteria
// (features/test-pyramid/targeted-runs.feature): `draiver test RUNG --select S` hands S
// verbatim to the rung's run: as $DRAIVER_SELECT, draiver's own evals rung maps it to
// promptfoo's --filter-pattern, and a selected run records nothing. The scratch attempt
// runs this repo's real evals rung command over the real evals/run.sh and case files;
// only the promptfoo binary is a stub (no agent, no spend).

const d74EvalsE3 = "task E3: main has moved — prepare only the branch's own change"

func init() {
	for text, fn := range map[string]StepFunc{
		"a drv-074 scratch attempt running draiver's real evals rung over a stub promptfoo": d74GivenRealEvalsRung,
		"a drv-074 scratch attempt whose evals rung ignores the selector":                   d74GivenBlindRung,
		`I run draiver test evals --only --select "task E3"`:                                d63Draiver("test", "evals", "--only", "--select", "task E3"),
		"I run draiver test evals --only without a selector":                                d63Draiver("test", "evals", "--only"),
		`I run draiver test evals --select "task E3" with --log`:                            d63Draiver("test", "evals", "--select", "task E3", "--log"),
		`promptfoo was asked to filter on exactly "task E3"`:                                d74ThenFilterPattern("task E3"),
		"promptfoo was given no filter pattern":                                             d74ThenFilterPattern(""),
		`only the evals case "` + d74EvalsE3 + `" ran`:                                      d74ThenCasesRan(d74EvalsE3),
		"every evals case ran":                                                              d74ThenCasesRan(),
		"the drv-074 lower unit rung did not run":                                           d63ThenUnitNotRun,
		"the drv-074 attempt has no test-result recorded":                                   d63ThenNoResult,
		"the selector-blind rung ran in full and exited zero":                               d74ThenBlindRan,
		"the selected run is refused before the evals rung runs":                            d74ThenRefused,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

// d74StubPromptfoo stands in for evals/node_modules/.bin/promptfoo. It records its
// argv (one per line) and, like promptfoo's --filter-pattern, keeps the case
// descriptions matching the pattern as a regex, writing them to cases-ran.txt.
// run.sh cds into evals/ and recreates _artifacts/ before calling it.
const d74StubPromptfoo = `#!/bin/sh
: > _artifacts/promptfoo-argv.txt
pat=
while [ $# -gt 0 ]; do
  printf '%s\n' "$1" >> _artifacts/promptfoo-argv.txt
  if [ "$1" = --filter-pattern ]; then pat=$2; fi
  shift
done
sed -n 's/^- description: "\(.*\)"$/\1/p' cases/*.yaml | grep -E -e "${pat}" > _artifacts/cases-ran.txt
echo "stub promptfoo: $(wc -l < _artifacts/cases-ran.txt) case(s) ran"
`

// d74GivenRealEvalsRung seeds an attempt whose evals rung is this repo's real one (its
// run: read from the repo's own .test-pyramid.yaml, minus the agent environment) over
// copies of the real evals/run.sh, config and cases, with a red unit rung below it.
func d74GivenRealEvalsRung(w *World, sr *StepRun) error {
	root, err := ovRepoRoot()
	if err != nil {
		return err
	}
	p, err := pyramid.Load(root)
	if err != nil {
		return err
	}
	var evals *pyramid.Level
	for i := range p.Levels {
		if p.Levels[i].Name == "evals" {
			evals = &p.Levels[i]
		}
	}
	if evals == nil {
		return fmt.Errorf("this repo's pyramid has no evals rung")
	}
	pyr := fmt.Sprintf(`levels:
  - name: unit
    run: "echo UNIT_RAN; false"
  - name: evals
    run: %q
    required: false
`, evals.Run)
	o, err := ovSeedCodebase(w, pyr)
	if err != nil {
		return err
	}
	cases, err := filepath.Glob(filepath.Join(root, "evals", "cases", "*.yaml"))
	if err != nil || len(cases) == 0 {
		return fmt.Errorf("no evals case files in the repo (%v)", err)
	}
	copies := []string{"evals/run.sh", "evals/promptfooconfig.yaml"}
	for _, c := range cases {
		rel, _ := filepath.Rel(root, c)
		copies = append(copies, rel)
	}
	for _, rel := range copies {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return err
		}
		if err := d74Write(o.checkout, rel, string(data), 0o644); err != nil {
			return err
		}
	}
	if err := d74Write(o.checkout, "evals/node_modules/.bin/promptfoo", d74StubPromptfoo, 0o755); err != nil {
		return err
	}
	attachText(sr, "evals-rung", fmt.Sprintf("this repo's evals rung run: %q\nscratch pyramid:\n%s", evals.Run, pyr))
	return nil
}

func d74GivenBlindRung(w *World, sr *StepRun) error {
	pyr := `levels:
  - name: unit
    run: "echo UNIT_RAN; false"
  - name: evals
    run: "echo FULL_SUITE_RAN"
    required: false
`
	if _, err := ovSeedCodebase(w, pyr); err != nil {
		return err
	}
	attachText(sr, "selector-blind-pyramid", pyr)
	return nil
}

func d74Write(dir, rel, body string, mode os.FileMode) error {
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(body), mode)
}

// d74ReadArt reads a file the stub promptfoo wrote under the scratch evals/_artifacts.
func d74ReadArt(w *World, name string) (string, error) {
	o, err := ovGet(w)
	if err != nil {
		return "", err
	}
	if o.runErr != nil {
		return "", fmt.Errorf("the evals run failed: %v\n%s", o.runErr, o.runOut)
	}
	data, err := os.ReadFile(filepath.Join(o.checkout, "evals", "_artifacts", name))
	if err != nil {
		return "", fmt.Errorf("stub promptfoo left no %s (did run.sh call it?): %w\n%s", name, err, o.runOut)
	}
	return string(data), nil
}

// d74ThenFilterPattern asserts promptfoo's argv carries `--filter-pattern want` as two
// whole arguments (want unchanged), or no --filter-pattern at all when want is empty.
func d74ThenFilterPattern(want string) StepFunc {
	return func(w *World, sr *StepRun) error {
		raw, err := d74ReadArt(w, "promptfoo-argv.txt")
		if err != nil {
			return err
		}
		attachText(sr, "promptfoo-argv", raw)
		args := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
		var got []string
		for i, a := range args {
			if a == "--filter-pattern" && i+1 < len(args) {
				got = append(got, args[i+1])
			}
		}
		switch {
		case want == "" && len(got) > 0:
			return fmt.Errorf("unselected run passed --filter-pattern %q", got)
		case want != "" && (len(got) != 1 || got[0] != want):
			return fmt.Errorf("--filter-pattern values %q, want exactly [%q]", got, want)
		}
		return nil
	}
}

// d74ThenCasesRan asserts the stub ran exactly want, or every case in the repo's case
// files when want is empty.
func d74ThenCasesRan(want ...string) StepFunc {
	return func(w *World, sr *StepRun) error {
		raw, err := d74ReadArt(w, "cases-ran.txt")
		if err != nil {
			return err
		}
		attachText(sr, "evals-cases-ran", raw)
		var got []string
		for _, l := range strings.Split(raw, "\n") {
			if l != "" {
				got = append(got, l)
			}
		}
		if len(want) == 0 {
			if want, err = d74AllCases(); err != nil {
				return err
			}
		}
		sort.Strings(got)
		sort.Strings(want)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			return fmt.Errorf("cases ran:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		return nil
	}
}

var d74DescRe = regexp.MustCompile(`(?m)^- description: "(.*)"$`)

func d74AllCases() ([]string, error) {
	root, err := ovRepoRoot()
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(root, "evals", "cases", "*.yaml"))
	if err != nil {
		return nil, err
	}
	var all []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		for _, m := range d74DescRe.FindAllStringSubmatch(string(data), -1) {
			all = append(all, m[1])
		}
	}
	if len(all) < 2 {
		return nil, fmt.Errorf("expected several evals cases, found %d", len(all))
	}
	return all, nil
}

func d74ThenBlindRan(w *World, sr *StepRun) error {
	o, err := ovGet(w)
	if err != nil {
		return err
	}
	if o.runErr != nil || !strings.Contains(o.runOut, "FULL_SUITE_RAN") {
		return fmt.Errorf("selector-blind rung did not run cleanly (%v):\n%s", o.runErr, o.runOut)
	}
	if strings.Contains(o.runOut, "UNIT_RAN") {
		return fmt.Errorf("the selected run climbed into the unit rung:\n%s", o.runOut)
	}
	return nil
}

func d74ThenRefused(w *World, sr *StepRun) error {
	o, err := ovGet(w)
	if err != nil {
		return err
	}
	if o.runErr == nil {
		return fmt.Errorf("selected --log was accepted:\n%s", o.runOut)
	}
	if !strings.Contains(o.runOut, "never be a gate result") {
		return fmt.Errorf("refusal does not say why:\n%s", o.runOut)
	}
	if strings.Contains(o.runOut, "== evals") || strings.Contains(o.runOut, "== unit") {
		return fmt.Errorf("a rung ran before the refusal:\n%s", o.runOut)
	}
	return nil
}
