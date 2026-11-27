package cmd

import (
	"strings"
	"testing"
)

// drv-063: a focused run (--tags/--dir/--name) runs ONLY the target rung, exporting
// the focus to it as $DRAIVER_FOCUS_*; a red lower rung is never reached.
func TestFocusedRunRunsOnlyTargetRungWithFocusEnv(t *testing.T) {
	pyramidCheckout(t, "PROJ-1", "0001", true, [][2]string{
		{"unit", "echo LOWER_RAN; false"},
		{"acceptance", `echo "TAGS=$DRAIVER_FOCUS_TAGS DIR=$DRAIVER_FOCUS_DIR NAME=$DRAIVER_FOCUS_NAME"`},
	})
	out, code := run(t, "test", "acceptance", "--tags", "@drv-046,@ui", "--dir", "features/x", "--name", "shown")
	if code != 0 {
		t.Fatalf("focused run exited %d:\n%s", code, out)
	}
	if strings.Contains(out, "LOWER_RAN") {
		t.Errorf("focused run climbed into the lower rung:\n%s", out)
	}
	if !strings.Contains(out, "TAGS=@drv-046,@ui DIR=features/x NAME=shown") {
		t.Errorf("focus env not exported to the rung:\n%s", out)
	}
	if !strings.Contains(out, "records no result") {
		t.Errorf("focused run does not say it records nothing:\n%s", out)
	}
}

// A focused run's exit code is the target rung's own.
func TestFocusedRunPropagatesRungFailure(t *testing.T) {
	pyramidCheckout(t, "PROJ-1", "0001", true, [][2]string{
		{"acceptance", "false"},
	})
	if out, code := run(t, "test", "acceptance", "--tags", "@x"); code == 0 {
		t.Fatalf("red focused rung exited 0:\n%s", out)
	}
}

// A focused run can never be a gate result: --log and --detach are refused before
// anything runs.
func TestFocusedRunRefusesLogAndDetach(t *testing.T) {
	for _, flag := range []string{"--log", "--detach"} {
		t.Run(flag, func(t *testing.T) {
			pyramidCheckout(t, "PROJ-1", "0001", true, [][2]string{
				{"acceptance", "echo RAN"},
			})
			out, code, err := runE(t, "test", "acceptance", "--tags", "@x", flag)
			if code == 0 || err == nil {
				t.Fatalf("focused %s was accepted:\n%s", flag, out)
			}
			if strings.Contains(out, "RAN") || !strings.Contains(err.Error(), "never be a gate result") {
				t.Fatalf("focused %s: want a refusal before running, got %v:\n%s", flag, err, out)
			}
		})
	}
}

// drv-074: --select hands an opaque selector to the target rung's run: verbatim as
// $DRAIVER_SELECT — spaces, regex metacharacters and quotes untouched — runs only that
// rung (with or without --only), and says it records nothing.
func TestSelectorReachesRungRunUnchanged(t *testing.T) {
	const sel = `task E3: main has moved — "only" (drv-0[0-9]+)$ `
	for _, only := range []bool{false, true} {
		t.Run(map[bool]string{false: "bare", true: "--only"}[only], func(t *testing.T) {
			pyramidCheckout(t, "PROJ-1", "0001", true, [][2]string{
				{"unit", "echo LOWER_RAN; false"},
				{"evals", `printf 'SELECT=[%s]\n' "$DRAIVER_SELECT"`},
			})
			args := []string{"test", "evals", "--select", sel}
			if only {
				args = append(args, "--only")
			}
			out, code := run(t, args...)
			if code != 0 {
				t.Fatalf("selected run exited %d:\n%s", code, out)
			}
			if !strings.Contains(out, "SELECT=["+sel+"]") {
				t.Errorf("selector did not reach the rung unchanged (want SELECT=[%s]):\n%s", sel, out)
			}
			if strings.Contains(out, "LOWER_RAN") {
				t.Errorf("selected run climbed into the lower rung:\n%s", out)
			}
			if !strings.Contains(out, "records no result") {
				t.Errorf("selected run does not say it records nothing:\n%s", out)
			}
		})
	}
}

// The selector is advisory: a rung that never reads $DRAIVER_SELECT still runs (in
// full) and its own verdict is the exit code.
func TestSelectorIgnoredByRungStillRuns(t *testing.T) {
	pyramidCheckout(t, "PROJ-1", "0001", true, [][2]string{
		{"evals", "echo FULL_SUITE"},
	})
	if out, code := run(t, "test", "evals", "--only", "--select", "E3"); code != 0 || !strings.Contains(out, "FULL_SUITE") {
		t.Fatalf("a rung ignoring the selector should still run: exit %d:\n%s", code, out)
	}
}

// Without --select, a $DRAIVER_SELECT inherited from the caller's shell is blanked, so
// a stray export can never quietly narrow an unselected (possibly recorded) run.
func TestUnselectedRunBlanksInheritedSelector(t *testing.T) {
	t.Setenv("DRAIVER_SELECT", "stray")
	pyramidCheckout(t, "PROJ-1", "0001", true, [][2]string{
		{"unit", `echo "SELECT=[$DRAIVER_SELECT]"`},
	})
	out, code := run(t, "test", "unit")
	if code != 0 || !strings.Contains(out, "SELECT=[]") {
		t.Fatalf("unselected run: exit %d, want $DRAIVER_SELECT blanked:\n%s", code, out)
	}
}

// A selected run can never be a gate result: --log and --detach are refused first.
func TestSelectedRunRefusesLogAndDetach(t *testing.T) {
	for _, flag := range []string{"--log", "--detach"} {
		t.Run(flag, func(t *testing.T) {
			pyramidCheckout(t, "PROJ-1", "0001", true, [][2]string{
				{"evals", "echo RAN"},
			})
			out, code, err := runE(t, "test", "evals", "--select", "E3", flag)
			if code == 0 || err == nil {
				t.Fatalf("selected %s was accepted:\n%s", flag, out)
			}
			if strings.Contains(out, "RAN") || !strings.Contains(err.Error(), "never be a gate result") {
				t.Fatalf("selected %s: want a refusal before running, got %v:\n%s", flag, err, out)
			}
		})
	}
}
