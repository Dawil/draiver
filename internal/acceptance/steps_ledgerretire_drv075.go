package acceptance

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Dawil/draiver/internal/audit"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/kb"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// drv-075: the belief store is retired. These steps drive the real `draiver` binary
// (overlayBin) over a scenario-local data root for the migration and the `new`
// refusal, the real web server for the board, and brief/recall for per-ticket
// continuity.

func init() {
	for text, fn := range map[string]StepFunc{
		"a data root with two codebase ledgers and an ordinary ticket":                                                                      d75GivenLedgers,
		"the drv-075 ledger migration runs":                                                                                                 d75WhenMigrate,
		"the drv-075 ledger migration runs again":                                                                                           d75WhenMigrateAgain,
		"each ledger has one investigation listing its live beliefs and none of its superseded ones":                                        d75ThenInvestigations,
		"each ledger is archived with its log still auditable, and the ordinary ticket is untouched":                                        d75ThenArchived,
		"the second migration creates no investigation and reports both ledgers as already migrated":                                        d75ThenRerunNoop,
		"an empty drv-075 data root":                                                                                                        d75GivenEmptyRoot,
		"draiver new with type codebase is refused with a pointer to investigations":                                                        d75ThenNewRefused,
		"a drv-075 board over a migrated ledger and a legacy unmigrated ledger":                                                             d75GivenBoard,
		"the board shows no Ledgers view, the migrated ledger is off the board and the legacy ledger is an ordinary card with flow metrics": d75ThenBoard,
		"an ordinary ticket with a superseded decision on a repo that also has a codebase ledger":                                           d75GivenTicketBesideLedger,
		"the ticket's brief lists its own live facts and no ledger, and recall walks the supersession chain":                                d75ThenBriefRecall,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

// d75World is the scenario's data root plus the real binary's outputs.
type d75World struct {
	dir, data, cfg, cache string
	repoA, repoB          string
	runs                  []string // migrate-ledgers outputs, in order
}

func d75Get(w *World) (*d75World, error) {
	d, _ := w.get("d75").(*d75World)
	if d == nil {
		return nil, fmt.Errorf("no drv-075 data root in this scenario")
	}
	return d, nil
}

func (d *d75World) root() store.Root { return store.Root{Dir: d.data} }

// run executes the real draiver binary against the scenario's isolated root.
func (d *d75World) run(args ...string) (string, error) {
	bin, err := overlayBin()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(bin, append([]string{"--data", d.data}, args...)...)
	cmd.Dir = d.dir
	drop := map[string]bool{"DRAIVER_DATA": true, "DRAIVER_CONFIG": true, "XDG_CACHE_HOME": true, "DRAIVER_ACTOR": true, "DRAIVER_ATTEMPT": true}
	for _, e := range os.Environ() {
		if i := strings.IndexByte(e, '='); i >= 0 && (drop[e[:i]] || strings.HasPrefix(e[:i], "DRAIVER_SESSION")) {
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	cmd.Env = append(cmd.Env, "DRAIVER_CONFIG="+d.cfg, "XDG_CACHE_HOME="+d.cache, "DRAIVER_ACTOR=human:acceptance")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	return out.String(), err
}

func d75Seed(w *World) (*d75World, error) {
	dir := mustTemp(w, "acc-d75-")
	d := &d75World{dir: dir, data: filepath.Join(dir, "data"), cfg: filepath.Join(dir, "config.json"), cache: filepath.Join(dir, "cache"),
		repoA: filepath.Join(dir, "app"), repoB: filepath.Join(dir, "web")}
	for _, p := range []string{d.data, d.repoA, d.repoB, d.cache} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
	}
	w.set("d75", d)
	return d, nil
}

// d75Ledger writes a legacy `type: codebase` ledger: `new` refuses the type now, so
// the spec is written directly, as a pre-drv-075 data root holds it.
func d75Ledger(root store.Root, id, repo string) error {
	if err := addTypedTicket(root, repo, id, "type: codebase\n"); err != nil {
		return err
	}
	return nil
}

func d75Log(root store.Root, ticket, att string, e event.Event) (event.Event, error) {
	if e.Actor == "" {
		e.Actor = "agent:acceptance"
	}
	return ticketlog.Append(root, ticket, att, e)
}

// d75GivenLedgers: LED-A (repo app) holds a superseded belief, its live
// replacement and a second perspective attempt with its own belief; LED-B (repo
// web) holds one belief; T-1 is an ordinary ticket on app.
func d75GivenLedgers(w *World, sr *StepRun) error {
	d, err := d75Seed(w)
	if err != nil {
		return err
	}
	root := d.root()
	if err := d75Ledger(root, "LED-A", d.repoA); err != nil {
		return err
	}
	old, err := d75Log(root, "LED-A", cbAtt, event.Event{Type: "gotcha", Body: "D75-OLD the build needs make"})
	if err != nil {
		return err
	}
	if _, err := d75Log(root, "LED-A", cbAtt, event.Event{Type: "gotcha", Body: "D75-LIVE-A1 the build needs only go build", Supersedes: []int{old.Seq}, Tags: []string{"build"}}); err != nil {
		return err
	}
	if out, err := d.run("attempt", "new", "LED-A", "--repo", d.repoA, "--base", "main"); err != nil {
		return fmt.Errorf("attempt new LED-A: %v\n%s", err, out)
	}
	if _, err := d75Log(root, "LED-A", "0002", event.Event{Type: "decision", Body: "D75-LIVE-A2 the event log is append-only"}); err != nil {
		return err
	}
	if err := d75Ledger(root, "LED-B", d.repoB); err != nil {
		return err
	}
	if _, err := d75Log(root, "LED-B", cbAtt, event.Event{Type: "note", Body: "D75-LIVE-B1 templates are embedded at build time"}); err != nil {
		return err
	}
	return addTypedTicket(root, d.repoA, "T-1", "")
}

func d75WhenMigrate(w *World, sr *StepRun) error {
	d, err := d75Get(w)
	if err != nil {
		return err
	}
	out, err := d.run("investigation", "migrate-ledgers")
	if err != nil {
		return fmt.Errorf("migrate-ledgers: %v\n%s", err, out)
	}
	d.runs = append(d.runs, out)
	attachText(sr, fmt.Sprintf("migrate-ledgers-run-%d", len(d.runs)), "$ draiver investigation migrate-ledgers\n"+out)
	return nil
}

func d75WhenMigrateAgain(w *World, sr *StepRun) error { return d75WhenMigrate(w, sr) }

// d75Investigation returns the genesis body of the one investigation on the
// codebase registered for repo.
func d75Investigation(d *d75World, cbID string) (string, error) {
	ids, err := d.root().ListAttempts(cbID)
	if err != nil {
		return "", err
	}
	if len(ids) != 1 {
		return "", fmt.Errorf("%s has %d investigations, want 1", cbID, len(ids))
	}
	events, err := ticketlog.Read(d.root(), cbID, ids[0])
	if err != nil {
		return "", err
	}
	a, err := project.LoadAttempt(d.root(), cbID, ids[0])
	if err != nil {
		return "", err
	}
	if a.Type != project.TypeInvestigation || a.Enabled {
		return "", fmt.Errorf("%s@%s: type %q enabled %v, want an unstarted investigation", cbID, ids[0], a.Type, a.Enabled)
	}
	return events[0].Body, nil
}

func d75ThenInvestigations(w *World, sr *StepRun) error {
	d, err := d75Get(w)
	if err != nil {
		return err
	}
	var evidence strings.Builder
	for _, c := range []struct {
		cb        string
		want, not []string
	}{
		{"cb-app", []string{"LED-A", "D75-LIVE-A1", "D75-LIVE-A2", "LED-A@0001", "LED-A@0002", "[build]"}, []string{"D75-OLD", "D75-LIVE-B1"}},
		{"cb-web", []string{"LED-B", "D75-LIVE-B1"}, []string{"D75-LIVE-A1", "D75-OLD"}},
	} {
		body, err := d75Investigation(d, c.cb)
		if err != nil {
			return err
		}
		for _, s := range c.want {
			if !strings.Contains(body, s) {
				return fmt.Errorf("%s@1 starting input is missing %q:\n%s", c.cb, s, body)
			}
		}
		for _, s := range c.not {
			if strings.Contains(body, s) {
				return fmt.Errorf("%s@1 starting input carries %q:\n%s", c.cb, s, body)
			}
		}
		fmt.Fprintf(&evidence, "$ draiver recall %s@1 1\n%s\n\n", c.cb, body)
	}
	attachText(sr, "migrated-investigations", evidence.String())
	return nil
}

func d75ThenArchived(w *World, sr *StepRun) error {
	d, err := d75Get(w)
	if err != nil {
		return err
	}
	root := d.root()
	var evidence strings.Builder
	for _, ref := range [][2]string{{"LED-A", "0001"}, {"LED-A", "0002"}, {"LED-B", "0001"}} {
		a, err := project.LoadAttempt(root, ref[0], ref[1])
		if err != nil {
			return err
		}
		if !a.Archived {
			return fmt.Errorf("%s/%s is not archived", ref[0], ref[1])
		}
		rep, err := audit.VerifyAttempt(root, ref[0], ref[1])
		if err != nil {
			return err
		}
		if !rep.OK {
			return fmt.Errorf("%s/%s log does not audit: %+v", ref[0], ref[1], rep)
		}
		fmt.Fprintf(&evidence, "%s/%s archived, %d events, audit ok\n", ref[0], ref[1], len(a.Events))
	}
	if a, err := project.LoadAttempt(root, "T-1", cbAtt); err != nil || a.Archived {
		return fmt.Errorf("ordinary ticket T-1 changed: archived=%v err=%v", a.Archived, err)
	}
	evidence.WriteString("T-1/0001 untouched (not archived)\n")
	attachText(sr, "ledgers-archived", evidence.String())
	return nil
}

func d75ThenRerunNoop(w *World, sr *StepRun) error {
	d, err := d75Get(w)
	if err != nil {
		return err
	}
	if len(d.runs) != 2 {
		return fmt.Errorf("want two migration runs, have %d", len(d.runs))
	}
	out := d.runs[1]
	for _, want := range []string{"already migrated LED-A → cb-app@1", "already migrated LED-B → cb-web@1", "0 investigation(s) created"} {
		if !strings.Contains(out, want) {
			return fmt.Errorf("second run output missing %q:\n%s", want, out)
		}
	}
	for _, cb := range []string{"cb-app", "cb-web"} {
		if ids, _ := d.root().ListAttempts(cb); len(ids) != 1 {
			return fmt.Errorf("%s has %d investigations after the rerun, want 1", cb, len(ids))
		}
	}
	attachText(sr, "rerun-noop", "$ draiver investigation migrate-ledgers   # second run\n"+out)
	return nil
}

func d75GivenEmptyRoot(w *World, sr *StepRun) error {
	_, err := d75Seed(w)
	return err
}

func d75ThenNewRefused(w *World, sr *StepRun) error {
	d, err := d75Get(w)
	if err != nil {
		return err
	}
	out, err := d.run("new", "X", "--title", "X", "--repo", d.repoA, "--base", "main", "--type", "codebase")
	if err == nil {
		return fmt.Errorf("new --type codebase succeeded:\n%s", out)
	}
	if !strings.Contains(out, "draiver investigation new") {
		return fmt.Errorf("refusal does not point at investigations:\n%s", out)
	}
	if d.root().Exists("X") {
		return fmt.Errorf("a refused new left ticket X behind")
	}
	attachText(sr, "new-type-codebase-refused", "$ draiver new X --title X --repo app --type codebase\n"+out)
	return nil
}

// d75GivenBoard: LED-OLD carries the retired type but was never migrated; LED-GONE
// was migrated (archived); ORD-1 is ordinary.
func d75GivenBoard(w *World, sr *StepRun) error {
	b, err := seedLedgerBoard(w, func(root store.Root, repo string) error {
		for _, t := range []struct{ id, typeLine string }{{"ORD-1", ""}, {"LED-OLD", "type: codebase\n"}, {"LED-GONE", "type: codebase\n"}} {
			if err := addTypedTicket(root, repo, t.id, t.typeLine); err != nil {
				return err
			}
		}
		return cbAppend(root, "LED-GONE", event.Event{Type: "archive", Outcome: "accepted", Body: "Archived after migration."})
	})
	if err != nil {
		return err
	}
	w.set("board", b)
	return nil
}

func d75ThenBoard(w *World, sr *StepRun) error {
	for _, path := range []string{"/", "/?view=ledgers"} {
		html, err := getHTML(w, path)
		if err != nil {
			return err
		}
		for _, want := range []string{`data-testid="flow-metrics"`, `data-testid="enable-btn-ORD-1-0001"`, `data-testid="enable-btn-LED-OLD-0001"`} {
			if !strings.Contains(html, want) {
				return fmt.Errorf("%s: missing %s", path, want)
			}
		}
		for _, bad := range []string{`board-view-ledgers`, `ledger-badge`, `card-LED-GONE-0001`, `codebase ledger`} {
			if strings.Contains(html, bad) {
				return fmt.Errorf("%s: still renders %s", path, bad)
			}
		}
	}
	return shoot(w, sr, "/", "board-no-ledger-view", true, `[data-testid="flow-metrics"]`, "")
}

func d75GivenTicketBesideLedger(w *World, sr *StepRun) error {
	d, err := d75Seed(w)
	if err != nil {
		return err
	}
	root := d.root()
	if err := d75Ledger(root, "LED-A", d.repoA); err != nil {
		return err
	}
	if _, err := d75Log(root, "LED-A", cbAtt, event.Event{Type: "gotcha", Body: "D75-LEDGERFACT a codebase belief"}); err != nil {
		return err
	}
	if err := addTypedTicket(root, d.repoA, "T-1", ""); err != nil {
		return err
	}
	old, err := d75Log(root, "T-1", cbAtt, event.Event{Type: "decision", Body: "D75-STALE chose cookies"})
	if err != nil {
		return err
	}
	_, err = d75Log(root, "T-1", cbAtt, event.Event{Type: "decision", Body: "D75-CURRENT chose tokens", Supersedes: []int{old.Seq}})
	return err
}

func d75ThenBriefRecall(w *World, sr *StepRun) error {
	d, err := d75Get(w)
	if err != nil {
		return err
	}
	brief, err := d.run("brief", "T-1", "--attempt", cbAtt)
	if err != nil {
		return fmt.Errorf("brief: %v\n%s", err, brief)
	}
	if !strings.Contains(brief, "D75-CURRENT") {
		return fmt.Errorf("brief lost the ticket's live fact:\n%s", brief)
	}
	for _, bad := range []string{"D75-STALE", "D75-LEDGERFACT", "LED-A", "Codebase ledger"} {
		if strings.Contains(brief, bad) {
			return fmt.Errorf("brief contains %q:\n%s", bad, brief)
		}
	}
	events, err := ticketlog.Read(d.root(), "T-1", cbAtt)
	if err != nil {
		return err
	}
	current := events[len(events)-1].Seq
	chain, err := d.run("recall", "T-1", "--attempt", cbAtt, "--chain", fmt.Sprint(current))
	if err != nil {
		return fmt.Errorf("recall --chain: %v\n%s", err, chain)
	}
	if !strings.Contains(chain, "D75-STALE") || !strings.Contains(chain, "D75-CURRENT") {
		return fmt.Errorf("recall --chain does not walk the supersession:\n%s", chain)
	}
	if live := kb.Fold(events).Live(); len(live) == 0 {
		return fmt.Errorf("no live facts")
	}
	attachText(sr, "per-ticket-brief-recall", "$ draiver brief T-1\n"+brief+"\n$ draiver recall T-1 --chain "+fmt.Sprint(current)+"\n"+chain)
	return nil
}
