package acceptance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/metrics"
	"github.com/Dawil/draiver/internal/reconcile"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// steps_touchrate_drv070.go realises drv-070's acceptance criteria
// (features/metrics/touch_rate_drv070.feature): touches (human-resolved escalations
// plus reviews sent back) per attempt, and the codebase touch rate over landed
// attempts, whole and per --split-at cohort. It reuses drv-054's runner (m54Run),
// world struct and checks, over its own world under the same key.

func init() {
	steps := map[string]StepFunc{
		"a drv-070 touch-rate world on widget-t":                                                          t70GivenWorld,
		"the touch rate is 6 touches over 3 landed, a rate of 2.0":                                        t70ThenWhole,
		"each attempt row carries its touches split into escalations resolved and changes requested":      t70ThenRows,
		"the touch-rate trend shows each week's sample size beside its rate":                              t70ThenTrend,
		"drv-921's 3 touches are in the numerator although it never landed":                               t70ThenAbandoned,
		"the before cohort's touch rate is 5.0 over 1 landed and the after cohort's is 0.5 over 2 landed": t70ThenCohorts,
		"the output shows the touch rate per cohort and a TOUCHES column": m54ThenOutputHas(
			"touch rate 5.00: 5 touch(es) (3 escalation(s) resolved, 2 changes requested) over 1 landed",
			"touch rate 0.50: 1 touch(es) (1 escalation(s) resolved, 0 changes requested) over 2 landed",
			"TOUCHES", "3 (2+1)"),
	}
	for _, args := range []string{
		"metrics --codebase widget-t --json",
		"metrics --codebase widget-t --split-at touch-change --json",
		"metrics --codebase widget-t --split-at touch-change",
	} {
		steps[`I run draiver "`+args+`"`] = m54Run(args)
	}
	for text, fn := range steps {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

// t70Event is one fixture log event. ref names an earlier event (by its index in the
// same list) that a resolution answers.
type t70Event struct {
	typ, actor string
	ref        int
	tags       []string
}

const (
	t70Agent = "agent:claude-code"
	t70Human = "human:acceptance"
)

// t70Attempt creates ticket on repo, records repo's current HEAD as its base, and
// appends evs.
func t70Attempt(root store.Root, ticket, repo string, evs []t70Event) error {
	id, err := m54Attempt(root, ticket, repo, "")
	if err != nil {
		return err
	}
	if err := reconcile.RecordCut(root, ticket, id, repo, "0.0.0-acceptance"); err != nil {
		return err
	}
	seqs := make([]int, len(evs))
	for i, e := range evs {
		ev := event.Event{Type: e.typ, Actor: e.actor, Tags: e.tags, Body: ticket + " " + e.typ}
		if e.typ == "resolution" {
			ev.Refs = []int{seqs[e.ref]}
		}
		got, err := ticketlog.Append(root, ticket, id, ev)
		if err != nil {
			return err
		}
		seqs[i] = got.Seq
	}
	return nil
}

func t70GivenWorld(w *World, sr *StepRun) error {
	dir, err := os.MkdirTemp("", "drv070-")
	if err != nil {
		return err
	}
	w.defer_(func() { os.RemoveAll(dir) })
	dir, _ = filepath.EvalSymlinks(dir)
	m := &m54World{dir: dir, data: filepath.Join(dir, "data")}
	m.root = store.Root{Dir: m.data}

	repo := filepath.Join(dir, "widget-t")
	if err := gitc(dir, "init", "-q", "-b", "main", repo); err != nil {
		return err
	}
	if err := m54v2WriteFiles(repo, map[string]string{"AGENTS.md": "# Agents\n"}); err != nil {
		return err
	}
	if err := gitc(repo, "add", "-A"); err != nil {
		return err
	}
	if err := gitc(repo, "commit", "-qm", "C0 widget-t"); err != nil {
		return err
	}
	h, a := t70Human, t70Agent
	before := map[string][]t70Event{
		"drv-920": {
			{typ: "escalation", actor: a}, {typ: "resolution", actor: h, ref: 0},
			{typ: "review", actor: a}, {typ: "decision", actor: h},
			{typ: "review", actor: a}, {typ: "done", actor: h},
		},
		"drv-921": {
			{typ: "escalation", actor: a}, {typ: "resolution", actor: h, ref: 0},
			{typ: "escalation", actor: a}, {typ: "resolution", actor: h, ref: 2},
			{typ: "review", actor: a}, {typ: "decision", actor: h},
			{typ: "decision", actor: a}, {typ: "archive", actor: h},
		},
	}
	after := map[string][]t70Event{
		"drv-922": {
			{typ: "escalation", actor: a, tags: []string{metrics.TagContextAutoStop}},
			{typ: "resolution", actor: h, ref: 0, tags: []string{metrics.TagContextAutoRestart}},
			{typ: "review", actor: a}, {typ: "done", actor: h},
		},
		"drv-923": {
			{typ: "escalation", actor: a}, {typ: "resolution", actor: h, ref: 0},
			{typ: "review", actor: a}, {typ: "done", actor: h},
		},
	}
	var desc strings.Builder
	add := func(set map[string][]t70Event) error {
		for _, t := range []string{"drv-920", "drv-921", "drv-922", "drv-923"} {
			evs, ok := set[t]
			if !ok {
				continue
			}
			if err := t70Attempt(m.root, t, repo, evs); err != nil {
				return fmt.Errorf("%s: %w", t, err)
			}
			fmt.Fprintf(&desc, "%s:", t)
			for _, e := range evs {
				fmt.Fprintf(&desc, " %s(%s%s)", e.typ, e.actor, strings.Join(append([]string{""}, e.tags...), " #"))
			}
			desc.WriteString("\n")
		}
		return nil
	}
	if err := add(before); err != nil {
		return err
	}
	if err := m54v2WriteFiles(repo, map[string]string{"AGENTS.md": "# Agents\nSay it once.\n"}); err != nil {
		return err
	}
	if err := gitc(repo, "commit", "-qam", "C1 AGENTS.md"); err != nil {
		return err
	}
	if err := gitc(repo, "tag", "touch-change"); err != nil {
		return err
	}
	if err := add(after); err != nil {
		return err
	}
	w.set("drv054", m)
	attachText(sr, "touch-rate-drv070-world", "widget-t "+repo+"\nC0: drv-920, drv-921 cut here (before)\nC1 touch-change: drv-922, drv-923 (after)\n\n"+desc.String())
	return nil
}

// t70Report is the slice of the codebase JSON these steps read.
type t70Report struct {
	Aggregate struct {
		TouchRate metrics.TouchRate `json:"touch_rate"`
	} `json:"aggregate"`
	Split *struct {
		Before struct {
			Aggregate struct {
				TouchRate metrics.TouchRate `json:"touch_rate"`
			} `json:"aggregate"`
		} `json:"before"`
		After struct {
			Aggregate struct {
				TouchRate metrics.TouchRate `json:"touch_rate"`
			} `json:"aggregate"`
		} `json:"after"`
	} `json:"split"`
	Rows []metrics.Row `json:"rows"`
}

func t70Get(w *World) (t70Report, error) {
	var rep t70Report
	m, err := m54Get(w)
	if err != nil {
		return rep, err
	}
	if err := json.Unmarshal([]byte(m.out), &rep); err != nil {
		return rep, fmt.Errorf("parse codebase JSON: %v\n%s", err, m.out)
	}
	return rep, nil
}

func t70Rate(t metrics.TouchRate) any {
	if t.Rate == nil {
		return nil
	}
	return *t.Rate
}

func t70ThenWhole(w *World, sr *StepRun) error {
	rep, err := t70Get(w)
	if err != nil {
		return err
	}
	t := rep.Aggregate.TouchRate
	return m54Check(sr, "touch-rate", map[string]any{
		"touches": t.Touches, "escalations_resolved": t.EscalationsResolved, "changes_requested": t.ChangesRequested,
		"attempts": t.Attempts, "landed": t.Landed, "rate": t70Rate(t),
	}, map[string]any{
		"touches": 6, "escalations_resolved": 4, "changes_requested": 2,
		"attempts": 4, "landed": 3, "rate": 2.0,
	})
}

func t70ThenRows(w *World, sr *StepRun) error {
	rep, err := t70Get(w)
	if err != nil {
		return err
	}
	got := map[string]any{}
	for _, r := range rep.Rows {
		if r.Touches == nil {
			return fmt.Errorf("%s row has no touches", r.Ticket)
		}
		got[r.Ticket] = fmt.Sprintf("total %d = %d escalations resolved + %d changes requested, landed %v, source %s",
			r.Touches.Total, r.Touches.EscalationsResolved, r.Touches.ChangesRequested, r.LandedAt != nil, r.Source)
	}
	return m54Check(sr, "touch-rows", got, map[string]any{
		"drv-920": "total 2 = 1 escalations resolved + 1 changes requested, landed true, source missing",
		"drv-921": "total 3 = 2 escalations resolved + 1 changes requested, landed false, source missing",
		"drv-922": "total 0 = 0 escalations resolved + 0 changes requested, landed true, source missing",
		"drv-923": "total 1 = 1 escalations resolved + 0 changes requested, landed true, source missing",
	})
}

func t70ThenTrend(w *World, sr *StepRun) error {
	rep, err := t70Get(w)
	if err != nil {
		return err
	}
	tr := rep.Aggregate.TouchRate.Trend
	j, _ := json.MarshalIndent(tr, "", "  ")
	attachText(sr, "touch-rate-trend", string(j))
	// Every event in the world is written now: one week, or two if the run straddles
	// a Monday. Either way the weeks sum to the totals and the last window covers all.
	if len(tr) == 0 || len(tr) > 2 {
		return fmt.Errorf("trend has %d weeks, want 1 or 2:\n%s", len(tr), j)
	}
	touches, landed := 0, 0
	for _, p := range tr {
		touches += p.Touches
		landed += p.Landed
	}
	last := tr[len(tr)-1]
	if touches != 6 || landed != 3 || last.WindowTouches != 6 || last.WindowLanded != 3 ||
		last.WindowRate == nil || *last.WindowRate != 2.0 {
		return fmt.Errorf("trend = %s", j)
	}
	return nil
}

func t70ThenAbandoned(w *World, sr *StepRun) error {
	rep, err := t70Get(w)
	if err != nil {
		return err
	}
	var row *metrics.Row
	for i := range rep.Rows {
		if rep.Rows[i].Ticket == "drv-921" {
			row = &rep.Rows[i]
		}
	}
	if row == nil || row.Touches == nil {
		return fmt.Errorf("no drv-921 row with touches")
	}
	t := rep.Aggregate.TouchRate
	// Without drv-921 the codebase would read 3 touches over 3 landed.
	return m54Check(sr, "abandoned-in-numerator", map[string]any{
		"drv-921 touches": row.Touches.Total, "drv-921 landed": row.LandedAt != nil,
		"codebase touches": t.Touches, "codebase landed": t.Landed, "codebase rate": t70Rate(t),
	}, map[string]any{
		"drv-921 touches": 3, "drv-921 landed": false,
		"codebase touches": 6, "codebase landed": 3, "codebase rate": 2.0,
	})
}

func t70ThenCohorts(w *World, sr *StepRun) error {
	rep, err := t70Get(w)
	if err != nil {
		return err
	}
	if rep.Split == nil {
		return fmt.Errorf("no split in the report")
	}
	b, a := rep.Split.Before.Aggregate.TouchRate, rep.Split.After.Aggregate.TouchRate
	return m54Check(sr, "touch-rate-cohorts", map[string]any{
		"before touches": b.Touches, "before landed": b.Landed, "before rate": t70Rate(b),
		"after touches": a.Touches, "after landed": a.Landed, "after rate": t70Rate(a),
	}, map[string]any{
		"before touches": 5, "before landed": 1, "before rate": 5.0,
		"after touches": 1, "after landed": 2, "after rate": 0.5,
	})
}
