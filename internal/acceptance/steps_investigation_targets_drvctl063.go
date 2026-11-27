package acceptance

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/Dawil/draiver/internal/session"
)

// drvctl-063 — the control plane accepts investigation targets
// (features/codebases/investigation_targets.feature). CLI-only, on drv-071's
// fixture: a data root with ticket D71-1 and investigations cb-d71app@1 and @2,
// each step shelling the real binary.

func init() {
	for text, fn := range map[string]StepFunc{
		"ctl status takes the codebase ID at 1, and the bare codebase ID names investigation 2": c63ThenStatus,
		"ctl logs and ctl stop take the codebase ID at 1":                                       c63ThenLogsStop,
		"ctl start resolves the codebase ID at 1 and then asks for a running ctl up":            c63ThenStart,
		"fork prints the plan-mode fork of the investigation's session":                         c63ThenFork,
		"an agent can log, escalate, read messages and brief on the codebase ID at 1":           c63ThenAgentVerbs,
		"the ticket resolves exactly as before, bare and with an attempt":                       c63ThenTicket,
		"unknown and malformed targets are refused naming both target forms":                    c63ThenRefused,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

// c63Expect runs a command and checks its combined output for every want, and
// whether it should have succeeded. It records the transcript for the artefact.
func c63Expect(d *d71World, ok bool, wants []string, args ...string) (string, error) {
	out, err := d71Run(d, args...)
	d.outputs = append(d.outputs, "$ draiver "+strings.Join(args, " ")+"\n"+out)
	if ok && err != nil {
		return out, fmt.Errorf("draiver %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	if !ok && err == nil {
		return out, fmt.Errorf("draiver %s: expected a failure\n%s", strings.Join(args, " "), out)
	}
	for _, w := range wants {
		if !strings.Contains(out, w) {
			return out, fmt.Errorf("draiver %s: output lacks %q:\n%s", strings.Join(args, " "), w, out)
		}
	}
	return out, nil
}

// c63Steps runs a list of expectations and attaches the whole transcript.
func c63Steps(w *World, sr *StepRun, name string, fn func(d *d71World) error) error {
	d, err := d71Get(w)
	if err != nil {
		return err
	}
	d.outputs = nil
	err = fn(d)
	attachText(sr, name, strings.Join(d.outputs, "\n"))
	return err
}

func c63ThenStatus(w *World, sr *StepRun) error {
	return c63Steps(w, sr, "ctl-status", func(d *d71World) error {
		out, err := c63Expect(d, true, []string{d71CB + "/0001"}, "ctl", "status", d71CB+"@1")
		if err != nil {
			return err
		}
		if strings.Contains(out, d71CB+"/0002") {
			return fmt.Errorf("ctl status %s@1 also listed @2:\n%s", d71CB, out)
		}
		out, err = c63Expect(d, true, []string{d71CB + "/0002"}, "ctl", "status", d71CB)
		if err == nil && strings.Contains(out, d71CB+"/0001") {
			return fmt.Errorf("ctl status %s (bare) should name only the latest:\n%s", d71CB, out)
		}
		return err
	})
}

func c63ThenLogsStop(w *World, sr *StepRun) error {
	return c63Steps(w, sr, "ctl-logs-stop", func(d *d71World) error {
		if _, err := c63Expect(d, true, []string{"no session stream yet"}, "ctl", "logs", d71CB+"@1"); err != nil {
			return err
		}
		_, err := c63Expect(d, true, []string{d71CB + "/0001 already stopped"}, "ctl", "stop", d71CB+"@1")
		return err
	})
}

func c63ThenStart(w *World, sr *StepRun) error {
	return c63Steps(w, sr, "ctl-start", func(d *d71World) error {
		if _, err := c63Expect(d, false, []string{"no running `ctl up`"}, "ctl", "start", d71CB+"@1"); err != nil {
			return err
		}
		_, err := c63Expect(d, false, []string{"draiver investigation new " + d71CB}, "ctl", "start", d71CB+"@1", "--new-attempt")
		return err
	})
}

func c63ThenFork(w *World, sr *StepRun) error {
	return c63Steps(w, sr, "fork", func(d *d71World) error {
		// fork reads session.json and runs in its worktree; a present dir is enough
		// for --print, which neither recreates nor execs anything.
		wt := mustTemp(w, "c63-wt-")
		if err := d.root.EnsureSessionDir(d71CB, "0001"); err != nil {
			return err
		}
		data, _ := json.Marshal(session.Identity{Adapter: "claude-code", SessionID: "inv-sess-1", Worktree: wt})
		if err := os.WriteFile(d.root.SessionMetaPath(d71CB, "0001"), data, 0o644); err != nil {
			return err
		}
		_, err := c63Expect(d, true, []string{"cwd: " + wt, "claude --resume inv-sess-1 --fork-session --permission-mode plan"},
			"fork", d71CB+"@1", "--print")
		return err
	})
}

func c63ThenAgentVerbs(w *World, sr *StepRun) error {
	return c63Steps(w, sr, "agent-verbs", func(d *d71World) error {
		agent := []string{"--actor", "agent:claude-code"}
		if _, err := c63Expect(d, true, []string{"on " + d71CB + "/0001"},
			append(agent, "log", d71CB+"@1", "--type", "note", "Read the resolved escalations.")...); err != nil {
			return err
		}
		if _, err := c63Expect(d, false, []string{"escalated " + d71CB + "/0001", "draiver resolve " + d71CB + " "},
			append(agent, "escalate", d71CB+"@1", "Which proposal should land first?")...); err != nil {
			return err
		}
		if _, err := c63Expect(d, true, nil, append(agent, "messages", d71CB+"@1")...); err != nil {
			return err
		}
		if _, err := c63Expect(d, false, []string{"park refused: " + d71CB + "/0001"}, append(agent, "park", d71CB+"@1")...); err != nil {
			return err
		}
		_, err := c63Expect(d, true, []string{"Read the resolved escalations.", "Which proposal should land first?"},
			append(agent, "brief", d71CB+"@1")...)
		return err
	})
}

func c63ThenTicket(w *World, sr *StepRun) error {
	return c63Steps(w, sr, "ticket-targets", func(d *d71World) error {
		for _, t := range []string{d71Ticket, d71Ticket + "@0001", d71Ticket + "@1"} {
			if _, err := c63Expect(d, true, []string{"# BRIEF " + d71Ticket + " / attempt 0001"}, "brief", t); err != nil {
				return err
			}
		}
		_, err := c63Expect(d, true, []string{d71Ticket + "/0001"}, "ctl", "status", d71Ticket)
		return err
	})
}

func c63ThenRefused(w *World, sr *StepRun) error {
	return c63Steps(w, sr, "refused-targets", func(d *d71World) error {
		both := []string{"<ticket>[@attempt]", "<codebase-id>[@n]"}
		for _, t := range []string{"NOPE-9", "cb-nope", d71CB + "@", "@1"} {
			for _, verb := range [][]string{{"ctl", "status"}, {"fork"}} {
				if _, err := c63Expect(d, false, both, append(verb, t)...); err != nil {
					return err
				}
			}
		}
		_, err := c63Expect(d, false, []string{"investigation " + d71CB + "@9 not found", d71CB + "@1, " + d71CB + "@2"}, "brief", d71CB+"@9")
		return err
	})
}
