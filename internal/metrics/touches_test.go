package metrics

import (
	"testing"
	"time"

	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/project"
)

// tev is a compact event for touch fixtures: type, actor, refs, tags, at day offset.
func tev(seq int, ty, actor string, day int, refs ...int) event.Event {
	return event.Event{Seq: seq, Type: ty, Actor: actor, Refs: refs,
		TS: time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC).AddDate(0, 0, day)}
}

const (
	hum = "human:dave"
	agt = "agent:claude-code"
)

func TestFoldTouches(t *testing.T) {
	autoRestart := tev(7, "resolution", hum, 0, 6)
	autoRestart.Tags = []string{TagContextAutoRestart}
	cases := []struct {
		name    string
		a       project.Attempt
		esc, cr int
		landed  bool
	}{
		{"clean landing", project.Attempt{State: project.Done, Events: []event.Event{
			tev(1, "created", hum, 0), tev(2, "review", agt, 0), tev(3, "done", hum, 1)}}, 0, 0, true},
		{"human resolution and send-back", project.Attempt{State: project.Done, Events: []event.Event{
			tev(1, "created", hum, 0), tev(2, "escalation", agt, 0), tev(3, "resolution", hum, 0, 2),
			tev(4, "review", agt, 1), tev(5, "decision", hum, 1), tev(6, "decision", hum, 1), // counted once
			tev(7, "review", agt, 2), tev(8, "done", hum, 2)}}, 1, 1, true},
		{"agent decision after review is not a send-back", project.Attempt{State: project.Review, Events: []event.Event{
			tev(1, "review", agt, 0), tev(2, "decision", agt, 0)}}, 0, 0, false},
		{"decision before any review is not a send-back", project.Attempt{State: project.Running, Events: []event.Event{
			tev(1, "decision", hum, 0)}}, 0, 0, false},
		{"auto-restart and parent resolutions are not touches", project.Attempt{State: project.Running, Events: []event.Event{
			tev(1, "escalation", agt, 0), tev(2, "resolution", "parent:drv-068", 0, 1),
			tev(6, "escalation", hum, 0), autoRestart}}, 0, 0, false},
		{"a resolution counts each escalation once", project.Attempt{State: project.Running, Events: []event.Event{
			tev(1, "escalation", agt, 0), tev(2, "escalation", agt, 0), tev(3, "resolution", hum, 0, 1, 2),
			tev(4, "resolution", hum, 0, 1), tev(5, "resolution", hum, 0, 99)}}, 2, 0, false},
		{"abandoned keeps its touches", project.Attempt{State: project.Review, Archived: true, Events: []event.Event{
			tev(1, "escalation", agt, 0), tev(2, "resolution", hum, 0, 1), tev(3, "review", agt, 1),
			tev(4, "decision", hum, 1), tev(5, "review", agt, 2), tev(6, "archive", hum, 3)}}, 1, 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, landed := FoldTouches(c.a)
			if got.EscalationsResolved != c.esc || got.ChangesRequested != c.cr || got.Total != c.esc+c.cr {
				t.Errorf("touches = %+v, want esc %d cr %d", got, c.esc, c.cr)
			}
			if (landed != nil) != c.landed {
				t.Errorf("landed = %v, want %v", landed, c.landed)
			}
		})
	}
}

func TestTouchRateOf(t *testing.T) {
	mk := func(a project.Attempt) Row {
		tc, at := FoldTouches(a)
		return Row{Touches: &tc, LandedAt: at}
	}
	landedClean := mk(project.Attempt{State: project.Done, Events: []event.Event{
		tev(1, "review", agt, 0), tev(2, "done", hum, 0)}}) // week of 2026-11-02
	landedTouchy := mk(project.Attempt{State: project.Done, Events: []event.Event{
		tev(1, "escalation", agt, 7), tev(2, "resolution", hum, 7, 1), tev(3, "review", agt, 8),
		tev(4, "decision", hum, 8), tev(5, "review", agt, 9), tev(6, "done", hum, 9)}}) // week of 11-09
	abandoned := mk(project.Attempt{State: project.Running, Archived: true, Events: []event.Event{
		tev(1, "escalation", agt, 21), tev(2, "resolution", hum, 21, 1)}}) // week of 11-23, never lands

	tr := TouchRateOf([]Row{landedClean, landedTouchy, abandoned, {}})
	if tr.Touches != 3 || tr.EscalationsResolved != 2 || tr.ChangesRequested != 1 || tr.Landed != 2 || tr.Attempts != 3 {
		t.Fatalf("touch rate = %+v", tr)
	}
	if tr.Rate == nil || *tr.Rate != 1.5 {
		t.Fatalf("rate = %v, want 1.5", tr.Rate)
	}
	weeks := []string{"2026-11-02", "2026-11-09", "2026-11-16", "2026-11-23"}
	if len(tr.Trend) != len(weeks) {
		t.Fatalf("trend = %+v", tr.Trend)
	}
	for i, w := range weeks {
		if tr.Trend[i].Week != w {
			t.Errorf("trend[%d].week = %s, want %s", i, tr.Trend[i].Week, w)
		}
	}
	last := tr.Trend[3]
	if last.Touches != 1 || last.Landed != 0 || last.Rate != nil {
		t.Errorf("last week = %+v", last)
	}
	if last.WindowTouches != 3 || last.WindowLanded != 2 || last.WindowRate == nil || *last.WindowRate != 1.5 {
		t.Errorf("last window = %+v", last)
	}
	if empty := TouchRateOf(nil); empty.Rate != nil || len(empty.Trend) != 0 || empty.Trend == nil {
		t.Errorf("empty = %+v", empty)
	}
}
