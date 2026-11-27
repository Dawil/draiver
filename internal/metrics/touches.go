package metrics

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/project"
)

// Touch rate (drv-070). A touch is a moment where a human had to step in: an
// escalation a human resolved, or a review claim a human sent back for changes.
// Touch rate is touches over attempts landed in Done. It is a dumb count, folded
// deterministically from the log. Touches are deliberately not categorised:
// interpreting them is an investigation's job (drv-071).

// TagContextAutoRestart is the tag the supervisor puts on the resolution it writes to
// its own context-auto-stop escalation (internal/limit.TagContextAutoRestart; not
// imported, to keep metrics free of the gate's dependencies). It is stamped with the
// supervisor's actor, which is a human one, but no human stepped in.
const TagContextAutoRestart = "context-auto-restart"

// TouchTrendWeeks is the trailing window, in weeks, of a trend point's window_rate.
const TouchTrendWeeks = 4

// Touches is one attempt's touch count, with the raw split. It is read from the log
// on every row in every mode, never persisted.
type Touches struct {
	Total               int `json:"total"`
	EscalationsResolved int `json:"escalations_resolved"`
	ChangesRequested    int `json:"changes_requested"`

	// at is each touch's timestamp (the resolution, or the reopening decision), for
	// the trend.
	at []time.Time
}

// FoldTouches derives an attempt's touches and, when it landed in Done, the time it
// landed (the last `done` event).
//
//   - escalations_resolved: distinct escalations on the attempt referenced by a
//     `resolution` whose actor is `human:*`. The supervisor's context-auto-restart
//     resolutions and a parent's `resolve --by` (`parent:*`) are not touches.
//   - changes_requested: review claims after which a `human:*` `decision` lands
//     before the next review or done. That decision is the Review → Running reopen
//     (project.Derive): the review was sent back rather than approved. A claim
//     counts once however many decisions follow it.
func FoldTouches(a project.Attempt) (Touches, *time.Time) {
	var t Touches
	escalations := map[int]bool{}
	resolved := map[int]bool{}
	reviewOpen := false // a review claim not yet followed by another review, done or a send-back
	var landed *time.Time
	for _, e := range a.Events {
		switch {
		case e.Type == "escalation":
			escalations[e.Seq] = true
		case e.Type == "resolution" && isHuman(e) && !slices.Contains(e.Tags, TagContextAutoRestart):
			for _, r := range e.Refs {
				if escalations[r] && !resolved[r] {
					resolved[r] = true
					t.EscalationsResolved++
					t.at = append(t.at, e.TS)
				}
			}
		case e.Type == "review":
			reviewOpen = true
		case e.Type == "done":
			reviewOpen = false
			ts := e.TS
			landed = &ts
		case e.Type == "decision" && reviewOpen && isHuman(e):
			reviewOpen = false
			t.ChangesRequested++
			t.at = append(t.at, e.TS)
		}
	}
	t.Total = t.EscalationsResolved + t.ChangesRequested
	if a.State != project.Done {
		landed = nil
	}
	return t, landed
}

func isHuman(e event.Event) bool { return strings.HasPrefix(e.Actor, "human:") }

// TouchRate is the codebase aggregate: touches over landed attempts. Every selected
// attempt's touches count in the numerator (abandoned, rejected or in review ones
// too, so a touch-heavy attempt that never landed cannot vanish from the metric);
// only attempts landed in Done count in the denominator.
type TouchRate struct {
	Touches             int `json:"touches"`
	EscalationsResolved int `json:"escalations_resolved"`
	ChangesRequested    int `json:"changes_requested"`
	// Attempts is how many attempts the numerator covers; Landed is the denominator,
	// the sample size to read the rate against.
	Attempts int `json:"attempts"`
	Landed   int `json:"landed"`
	// Rate is touches / landed, null when nothing landed.
	Rate  *float64     `json:"rate"`
	Trend []TouchPoint `json:"trend"`
}

// TouchPoint is one week of the touch-rate trend. A touch falls in the week of its
// timestamp, a landing in the week of its done event, so an abandoned attempt's
// touches still show. Weeks run Monday to Sunday, UTC, and empty weeks between the
// first and last are present with zeros, so the series has no gaps.
type TouchPoint struct {
	Week    string   `json:"week"` // the Monday, YYYY-MM-DD
	Touches int      `json:"touches"`
	Landed  int      `json:"landed"`
	Rate    *float64 `json:"rate"` // this week alone; null when nothing landed
	// The trailing TouchTrendWeeks weeks, this one included. WindowLanded is the
	// sample size behind WindowRate.
	WindowTouches int      `json:"window_touches"`
	WindowLanded  int      `json:"window_landed"`
	WindowRate    *float64 `json:"window_rate"`
}

// TouchRateOf aggregates rows. Rows without Touches (never folded) are skipped.
func TouchRateOf(rows []Row) TouchRate {
	tr := TouchRate{Trend: []TouchPoint{}}
	touches := map[time.Time]int{}
	landed := map[time.Time]int{}
	for _, r := range rows {
		if r.Touches == nil {
			continue
		}
		tr.Attempts++
		tr.Touches += r.Touches.Total
		tr.EscalationsResolved += r.Touches.EscalationsResolved
		tr.ChangesRequested += r.Touches.ChangesRequested
		for _, at := range r.Touches.at {
			touches[weekOf(at)]++
		}
		if r.LandedAt != nil {
			tr.Landed++
			landed[weekOf(*r.LandedAt)]++
		}
	}
	tr.Rate = ratio(tr.Touches, tr.Landed)

	var weeks []time.Time
	for w := range touches {
		weeks = append(weeks, w)
	}
	for w := range landed {
		if _, ok := touches[w]; !ok {
			weeks = append(weeks, w)
		}
	}
	if len(weeks) == 0 {
		return tr
	}
	sort.Slice(weeks, func(i, j int) bool { return weeks[i].Before(weeks[j]) })
	for w := weeks[0]; !w.After(weeks[len(weeks)-1]); w = w.AddDate(0, 0, 7) {
		p := TouchPoint{Week: w.Format("2006-01-02"), Touches: touches[w], Landed: landed[w]}
		p.Rate = ratio(p.Touches, p.Landed)
		for k := 0; k < TouchTrendWeeks; k++ {
			b := w.AddDate(0, 0, -7*k)
			p.WindowTouches += touches[b]
			p.WindowLanded += landed[b]
		}
		p.WindowRate = ratio(p.WindowTouches, p.WindowLanded)
		tr.Trend = append(tr.Trend, p)
	}
	return tr
}

// weekOf is the Monday 00:00 UTC that starts t's week.
func weekOf(t time.Time) time.Time {
	t = t.UTC()
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

func ratio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	f := float64(n) / float64(d)
	return &f
}
