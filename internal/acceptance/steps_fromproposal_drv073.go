package acceptance

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/audit"
)

// drv-073 — `draiver new <ID> --from-proposal` (features/codebases/from_proposal.feature).
// CLI-only, on the drv-072 fixture (d72World): the real binary against an isolated
// data root and config, with a real git repo as the investigation's codebase.

func init() {
	for text, fn := range map[string]StepFunc{
		"a human creates ticket FORGE-17 from the first proposal":                     d73WhenCreateFirst,
		"a human creates ticket FORGE-18 from the second proposal with its own title": d73WhenCreateSecondTitled,
		"ticket FORGE-17 exists with the proposal's title, body and provenance":       d73ThenSeeded,
		"ticket FORGE-18 carries the title the human gave":                            d73ThenTitled,
		"proposal ls shows both proposals accepted as their tickets":                  d73ThenLs,
		"draiver audit passes for the investigation and both tickets":                 d73ThenAudit,
		"creating another ticket from the first proposal is refused":                  d73ThenReuseRefused,
		"creating a ticket from the rejected proposal is refused":                     d73ThenRejectedRefused,
		"the agent cannot create a ticket from a proposal":                            d73ThenAgentRefused,
		"creating a ticket from the proposal accepted without one is refused":         d73ThenBareAcceptRefused,
		"creating a ticket from the null proposal is refused":                         d73ThenNullRefused,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

const (
	d73First       = "FORGE-17"
	d73Second      = "FORGE-18"
	d73FirstTitle  = "Document the migration order" // the first proposal's provisional title (d72WhenProposeTwo)
	d73SecondTitle = "Name the missing rung in the review refusal"
)

func d73WhenCreateFirst(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "new", d73First, "--from-proposal", d72First)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "accepted proposal "+d72First) || !strings.Contains(out, "as ticket "+d73First) {
		return fmt.Errorf("new --from-proposal output does not report the acceptance:\n%s", out)
	}
	d72Transcript(sr, d, "new-from-proposal")
	return nil
}

func d73WhenCreateSecondTitled(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	if _, err := d72Do(d, d72Human, "new", d73Second, "--from-proposal", d72Second, "--title", d73SecondTitle); err != nil {
		return err
	}
	d72Transcript(sr, d, "new-from-proposal-titled")
	return nil
}

func d73ThenSeeded(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	spec, err := os.ReadFile(d.root.SpecPath(d73First))
	if err != nil {
		return err
	}
	m, err := attempt.LoadMeta(d.root, d73First, "0001")
	if err != nil {
		return err
	}
	attachText(sr, "FORGE-17-spec.md", fmt.Sprintf("%s\n--- attempt 0001: repo=%s base=%s", spec, m.Repo, m.Base))
	for _, want := range []string{
		"id: " + d73First,
		"title: " + d73FirstTitle,
		"proposal: " + d72First,
		"investigation: " + d72Inv,
		"# " + d73FirstTitle,
		"Add an AGENTS.md line on migrations.",
		"Eval: evals/migrations flips from failing to passing.",
	} {
		if !strings.Contains(string(spec), want) {
			return fmt.Errorf("FORGE-17 spec.md lacks %q:\n%s", want, spec)
		}
	}
	if m.Repo != d.repo {
		return fmt.Errorf("FORGE-17's repo is %q, want the investigation's codebase %q", m.Repo, d.repo)
	}
	if m.Base != "main" {
		return fmt.Errorf("FORGE-17's base is %q, want main", m.Base)
	}
	return nil
}

func d73ThenTitled(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "brief", d73Second)
	attachText(sr, "FORGE-18-brief", out)
	if err != nil {
		return err
	}
	if !strings.Contains(out, d73SecondTitle) {
		return fmt.Errorf("FORGE-18's brief lacks the human's --title %q:\n%s", d73SecondTitle, out)
	}
	spec, err := os.ReadFile(d.root.SpecPath(d73Second))
	if err != nil {
		return err
	}
	if strings.Contains(string(spec), "title: Clearer error") {
		return fmt.Errorf("--title did not override the provisional title:\n%s", spec)
	}
	return nil
}

func d73ThenLs(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Do(d, d72Human, "proposal", "ls", d72Inv)
	if err != nil {
		return err
	}
	js, err := d72Do(d, d72Human, "proposal", "ls", d72Inv, "--json")
	if err != nil {
		return err
	}
	attachText(sr, "proposal-ls", out+"\n"+js)
	for _, want := range []string{d72First + "  accepted → " + d73First, d72Second + "  accepted → " + d73Second, "Done"} {
		if !strings.Contains(out, want) {
			return fmt.Errorf("proposal ls lacks %q:\n%s", want, out)
		}
	}
	var rows []struct {
		ID, Status, Ticket string
	}
	if err := json.Unmarshal([]byte(js), &rows); err != nil {
		return err
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.ID] = r.Status + " " + r.Ticket
	}
	if got[d72First] != "accepted "+d73First || got[d72Second] != "accepted "+d73Second {
		return fmt.Errorf("proposal ls --json: %v", got)
	}
	return nil
}

func d73ThenAudit(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	var all []string
	for _, t := range []string{d72CB, d73First, d73Second} {
		out, err := d72Do(d, d72Human, "audit", t)
		all = append(all, out)
		if err != nil {
			attachText(sr, "audit", strings.Join(all, "\n"))
			return err
		}
		if !strings.Contains(out, "chain intact") {
			attachText(sr, "audit", strings.Join(all, "\n"))
			return fmt.Errorf("audit %s did not report an intact chain:\n%s", t, out)
		}
		if res, err := audit.VerifyAttempt(d.root, t, "0001"); err != nil || !res.OK {
			return fmt.Errorf("audit %s: %v %s", t, err, res.Reason)
		}
	}
	attachText(sr, "audit", strings.Join(all, "\n"))
	return nil
}

// d73Refused runs `new <id> --from-proposal <p>` as actor, requiring it to fail
// with every want in its message and to leave no ticket <id> behind.
func d73Refused(w *World, sr *StepRun, actor, id, p string, wants ...string) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	out, err := d72Run(d, actor, "new", id, "--from-proposal", p)
	attachText(sr, "refused", out)
	if err == nil {
		return fmt.Errorf("new %s --from-proposal %s was not refused:\n%s", id, p, out)
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			return fmt.Errorf("refusal lacks %q:\n%s", want, out)
		}
	}
	if d.root.Exists(id) {
		return fmt.Errorf("a refused new --from-proposal left ticket %s behind", id)
	}
	return nil
}

func d73ThenReuseRefused(w *World, sr *StepRun) error {
	return d73Refused(w, sr, d72Human, "FORGE-99", d72First, "already accepted", "became ticket "+d73First)
}

func d73ThenRejectedRefused(w *World, sr *StepRun) error {
	return d73Refused(w, sr, d72Human, "FORGE-99", d72Second, "already rejected", "only an open proposal")
}

func d73ThenAgentRefused(w *World, sr *StepRun) error {
	d, err := d72Get(w)
	if err != nil {
		return err
	}
	// A fresh open proposal, so the refusal is about the actor, not its state.
	out, err := d72Do(d, d72Agent, "propose", "A third idea", "--body", d.body, "--investigation", d72Inv)
	if err != nil {
		return err
	}
	_, rest, ok := strings.Cut(out, "recorded proposal ")
	id, _, _ := strings.Cut(rest, ":")
	if !ok || id == "" {
		return fmt.Errorf("propose output names no proposal:\n%s", out)
	}
	return d73Refused(w, sr, d72Agent, "FORGE-99", id, "human's decision")
}

func d73ThenBareAcceptRefused(w *World, sr *StepRun) error {
	return d73Refused(w, sr, d72Human, "FORGE-99", d72First, "already accepted", "without a ticket")
}

func d73ThenNullRefused(w *World, sr *StepRun) error {
	return d73Refused(w, sr, d72Human, "FORGE-99", d72First, "null proposal", "no ticket to create")
}
