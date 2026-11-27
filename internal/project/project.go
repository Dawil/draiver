// Package project derives an attempt's control state — the human's relationship
// to it — from its append-only log, and renders the generated state.md
// projection. Each attempt on a ticket has its own state.
package project

import (
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Dawil/draiver/internal/agent"
	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/proposal"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// State is a control state: the human's relationship to the attempt, not its
// progress.
type State string

const (
	Running State = "Running"  // agent working, no action; rendered as a count
	Pending State = "Pending"  // enabled, no live agent, self-resolving wait; a count, below Needs-me
	NeedsMe State = "Needs me" // unresolved escalation — the board
	Review  State = "Review"   // agent claims done; a claim, not a fact
	Done    State = "Done"     // closed
)

// Ticket types (drv-037). The type carries identity — what a ticket *is* —
// distinct from State, which carries what is happening to it. A TypeTicket is an
// ordinary unit of work (the default, so every pre-drv-037 ticket is one); a
// TypeCodebase is a belief *ledger* for a codebase, not a unit of work, so it
// never actuates (no enable, no reconciler run), rests Parked, and never reaches
// Done — see NormalizeType and restingState. See docs/belief-store.md.
//
// TypeInvestigation (drv-071) marks an investigation: an attempt on a codebase
// that turns its history into proposals rather than a spec into a diff. Its
// container "ticket" is the codebase ID (`<cb-id>/attempts/<n>`), created only by
// `draiver investigation new`. Unlike a ledger it is work, so it gets the ordinary
// state machine; what differs is its system prompt (handbook.Select) and that the
// codebase metrics aggregate leaves it out. See docs/codebases.md.
const (
	TypeTicket        = "ticket"
	TypeCodebase      = "codebase"
	TypeInvestigation = "investigation"
)

// NormalizeType resolves a raw `type:` frontmatter value to a known ticket type.
// An absent value defaults to TypeTicket, so every existing ticket (which carries
// no `type:`) is an ordinary ticket and serialises identically. Any value that is
// neither known type is rejected with an error (drv-037 decision #4: reject-unknown,
// so a typo like `codbase` fails loudly at author/load time rather than silently
// degrading a ledger to an ordinary ticket).
func NormalizeType(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "":
		return TypeTicket, nil
	case TypeTicket:
		return TypeTicket, nil
	case TypeCodebase:
		return TypeCodebase, nil
	case TypeInvestigation:
		return TypeInvestigation, nil
	default:
		return "", fmt.Errorf("unknown ticket type %q: want %q, %q or %q", raw, TypeTicket, TypeCodebase, TypeInvestigation)
	}
}

// SpecMeta is the identity carried in a ticket's spec.md frontmatter.
type SpecMeta struct {
	ID       string `yaml:"id"`
	Title    string `yaml:"title"`
	Type     string `yaml:"type"` // ticket (default) | codebase | investigation — see NormalizeType (drv-037, drv-071)
	Project  string `yaml:"project"`
	Team     string `yaml:"team"`
	Assignee string `yaml:"assignee"`
	// Proposal and Investigation are a ticket's provenance when it was created by
	// `draiver new <ID> --from-proposal` (drv-073): the accepted proposal
	// (`<cb-id>@<n>#<k>`) and the investigation that raised it (`<cb-id>@<n>`).
	Proposal      string `yaml:"proposal,omitempty"`
	Investigation string `yaml:"investigation,omitempty"`
}

// Attempt is one attempt's identity plus its derived control state and log. It
// is the unit rendered as a board card.
type Attempt struct {
	Ticket   string
	ID       string // attempt id
	Title    string // from ticket spec
	Type     string // ticket (default) | codebase — the ticket's identity (drv-037)
	Assignee string
	Tool     string // from attempt.md
	Model    string
	Repo     string // local git working-tree path the attempt targets (from attempt.md)
	Base     string // branch the attempt lands back into (from attempt.md; drvctl-021)

	// Overlay and OverlayCommit are the test-pyramid overlay (drv-041) a `draiver test`
	// run resolved its pyramid from and the exact overlay commit it used, recorded in
	// attempt.md provenance so a run or review env is explainable after the fact. Empty
	// when no overlay was active (an in-repo pyramid, or none). Surfaced read-only on the
	// board/attempt view.
	Overlay       string
	OverlayCommit string

	State           State
	Enabled         bool // directly opted into daemon supervision (durable; see DeriveEnabled)
	Archived        bool // taken off the board (see DeriveArchived)
	Events          []event.Event
	OpenEscalations []event.Event // escalations with no later resolution

	// Supervision is the attempt's per-ticket coordinator-supervision override
	// (drvctl-042), SupervisionDefault when none is set — the last `supervision`
	// log event wins (see DeriveSupervision). It is the dial on reverse-`wants:`
	// activation: on a child escalation, only a coordinator whose effective mode
	// (this override folded over the config default, see Effective) is pre-digest
	// is woken. A durable, log-derived bit like Enabled.
	Supervision Supervision

	// Desired and Live are runtime bits a presentation caller fills to derive the
	// Pending control state (see Control); both default false on a log-only load, so
	// the log tier (reconciler, brief) is unaffected. Desired is effective
	// supervised-desiredness — directly enabled OR enabled-via-parent down `wants:`
	// (drvctl-038), computed by DeriveDesired — as distinct from the durable, direct
	// Enabled bit. Live is whether a runtime probe (session.Alive) found a live agent.
	Desired bool
	Live    bool

	// WaitingReason is the human-facing "waiting on X" line a board card shows for a
	// Pending attempt (drvweb-015), filled by the presentation caller from
	// WaitingReason(). Empty on a log-only load and for every non-Pending attempt, so
	// the card renders it only where it means something.
	WaitingReason string

	// EscalatedTo is the pre-digest parent this attempt's open escalation has moved
	// up to (drvctl-050), filled by the presentation caller from DeriveEscalated.
	// When set, BoardState projects a Needs-me child as Pending "escalated to <P>":
	// the escalation leaves the human inbox and is carried by the parent instead. A
	// runtime bit like Desired/Live/WaitingReason — empty on a log-only load and
	// under passthrough, so the log tier is untouched and off the hash chain.
	EscalatedTo string

	// Metrics is the attempt's final prompt-caching tally, folded into attempt.md
	// on retire (drvctl-031). Nil until an attempt retires with a metered session,
	// so a card renders the cache panel only once there is something to show.
	Metrics *agent.Metrics

	// Coordinator, WakeChild and QueueDepth are the coordinator-card presentation
	// bits (drvweb-023), filled by the web board caller from DeriveCoordinatorSignal
	// exactly as WaitingReason/EscalatedTo are filled — empty/zero on a log-only load
	// and for a non-coordinator attempt. Coordinator is true when this attempt's
	// ticket carries `wants:` edges (IsCoordinator); WakeChild is the child named by
	// the latest in-flight `woken-by` activation (the board's "why", empty when the
	// manager is not currently woken); QueueDepth is the count of child doorbells
	// waiting behind the current activation.
	Coordinator bool
	WakeChild   string
	QueueDepth  int

	// Favourited is the per-viewer "starred" presentation bit (drv-050), filled by
	// the web board caller from the viewing user's favourites cookie (applyFaves) —
	// exactly as Desired/Live/WaitingReason are filled. It is a view preference of the
	// person looking at the board, never ticket state: empty on a log-only load and off
	// the hash chain, and the server persists nothing. When true the card's star renders
	// filled/visible and the card sorts above non-favourites within its column.
	Favourited bool
}

// isLifecycle reports whether an event type moves the control state: the last
// such event (subject to the open-escalation override) decides the derived
// state. `decision` is a lifecycle event so that logging one against a Review
// attempt reopens it — as the latest lifecycle marker a `decision` displaces the
// prior `review`, and since it is neither `done` nor `review` Derive falls
// through to Running. That is the first-class Review → Running transition: a
// human (or a resumed agent) revising a "done" claim writes a decision whose
// text is the recorded reason, with no escalate/resolve workaround. Decisions
// logged during ordinary work keep an already-Running attempt Running, so the
// rule is invisible except when it reopens.
func isLifecycle(t string) bool {
	switch t {
	case "escalation", "review", "decision", "done":
		return true
	}
	return false
}

// Derive computes the control state and the set of unresolved escalations from
// an attempt's events (which must be in seq order). Precedence, first match
// wins: Done > Needs me (open escalation) > Review > Running. A `decision`
// logged after a `review` becomes the latest lifecycle marker and lands in the
// default Running branch, returning a reviewed attempt to active work.
func Derive(events []event.Event) (State, []event.Event) {
	resolved := map[int]bool{}
	for _, e := range events {
		if e.Type == "resolution" {
			for _, r := range e.Refs {
				resolved[r] = true
			}
		}
	}

	var open []event.Event
	var lastLifecycle *event.Event
	for i := range events {
		e := events[i]
		if e.Type == "escalation" && !resolved[e.Seq] {
			open = append(open, e)
		}
		if isLifecycle(e.Type) {
			lastLifecycle = &events[i]
		}
	}

	switch {
	case lastLifecycle != nil && lastLifecycle.Type == "done":
		return Done, open
	case len(open) > 0:
		return NeedsMe, open
	case lastLifecycle != nil && lastLifecycle.Type == "review":
		return Review, open
	default:
		return Running, open
	}
}

// restingState folds a ticket's type into its event-derived control state (drv-037).
// For an ordinary ticket it is the identity — the log-derived state stands. For a
// codebase ledger it rewrites two cases of the normal state machine:
//
//   - Running (the default resting state) → Pending. A ledger has no setpoint and
//     no actuation loop, so its resting state is Parked (Pending, the resting but
//     non-finalised state): it must not look Running, so the reconciler — which
//     admits precisely log-Running enabled attempts — never picks it up, and the
//     Running/attention rollups (which tally only Done/Review/Running/Needs-me)
//     never count it. This is the one place Pending is named in the *log* tier
//     rather than as Control's read-time projection; it is safe precisely because
//     a ledger is never desired, so there is no admission for a log-Pending to
//     black-hole (contrast Control's note).
//   - Done → Pending. A ledger never converges — belief accrues indefinitely — so
//     the Done transition is excluded: a stray `done` collapses back to the Parked
//     rest rather than closing the ledger. Its only terminal state is Archived
//     (DeriveArchived, an orthogonal axis, is unaffected and still works).
//
// Needs-me (an open escalation) and Review pass through unchanged: a ledger still
// surfaces to the human through the normal state machine.
func restingState(state State, ticketType string) State {
	if ticketType != TypeCodebase {
		return state
	}
	switch state {
	case Running, Done:
		return Pending
	default:
		return state
	}
}

// deriveTyped is Derive with the ticket type folded in. A ledger rests via
// restingState. An investigation (drv-072) is Done exactly when its proposals say
// so — at least one live proposal and every live one settled (proposal.Done) — so
// its log-derived Done is ignored: a stray `done` event can't finish an
// investigation that has no proposals. Otherwise it follows the ordinary machine.
func deriveTyped(events []event.Event, ticketType string) (State, []event.Event) {
	if ticketType != TypeInvestigation {
		state, open := Derive(events)
		return restingState(state, ticketType), open
	}
	kept := make([]event.Event, 0, len(events))
	for _, e := range events {
		if e.Type != "done" {
			kept = append(kept, e)
		}
	}
	state, open := Derive(kept)
	if proposal.Done(events) {
		state = Done
	}
	return state, open
}

// Control folds runtime desiredness + liveness into the log-derived control state
// to yield the board's effective state — the one place Pending is named. Pending
// is the sole control state the log cannot name on its own: a desired attempt
// whose log state is Running but which has no live agent is not being worked, it is
// a self-resolving wait for a gate to open or an activation to fire (zero human
// attention, below Needs-me). Every other state passes through unchanged; an
// undesired or already-live Running attempt is not Pending.
//
// `desired` is effective supervised-desiredness — directly enabled OR
// enabled-via-parent (see DeriveDesired) — not the durable, direct Enabled bit: an
// enabled-via-parent child not yet admitted must still derive Pending. `live` is
// the caller's runtime probe (session.Alive); the project tier never touches the
// process table itself.
//
// This is deliberately a read-time projection, kept OFF Attempt.State and OUT of
// Derive (the log tier stays pure — no new event, the hash chain stays clean). The
// reconciler admits precisely the log-Running desired attempts (see
// reconcile.desired); folding Pending into Attempt.State would make those very
// attempts stop looking Running and the daemon would never admit them — Pending
// would be a black hole. So the log projection keeps saying Running and only the
// board view (this function) shows Pending.
func Control(state State, desired, live bool) State {
	if state == Running && desired && !live {
		return Pending
	}
	return state
}

// Control is the attempt's effective board state, folding its runtime Desired and
// Live bits (which a presentation caller fills via DeriveDesired and session.Alive)
// into the log-derived State. See the package-level Control function.
func (a Attempt) Control() State { return Control(a.State, a.Desired, a.Live) }

// BoardState is the fully-projected board state: Control's desired/live fold plus
// the pre-digest move-up (drvctl-050). A Needs-me child whose escalation has been
// absorbed by an enabled pre-digest parent (EscalatedTo set, from DeriveEscalated)
// projects as Pending — off the human inbox, attributed to the parent — while its
// log and derived State stay Needs-me. Every other state passes through Control
// unchanged; with EscalatedTo empty (passthrough, no qualifying wanter) BoardState
// is exactly Control. Like Control, a deliberately read-time projection: nothing
// is written, the hash chain stays clean.
func (a Attempt) BoardState() State {
	st := a.Control()
	if st == NeedsMe && a.EscalatedTo != "" {
		return Pending
	}
	return st
}

// EscalatedReason is the "escalated to <P>" line a board card shows for a child
// whose escalation moved up to a pre-digest parent — the Pending WaitingReason for
// a moved-up card, distinct from the forward-gate "waiting on X" reason. The parent
// id is backticked so the board's Markdown render sets it as code.
func EscalatedReason(parent string) string {
	return "escalated to `" + parent + "`"
}

// DeriveEnabled reports whether an attempt has opted into daemon supervision.
// Enablement is a separate axis from control state (State): a Running attempt is
// merely "a human could pick this up," not "the supervisor will auto-spawn an
// agent on it now." An attempt joins the supervised fleet only after an explicit
// `enable`, so the default is disabled — the last enable/disable event wins, and
// with neither present it is off. Both events live in the hash chain like every
// other, so the bit is durable and replays from the log via brief.
func DeriveEnabled(events []event.Event) bool {
	enabled := false
	for _, e := range events {
		switch e.Type {
		case "enable":
			enabled = true
		case "disable":
			enabled = false
		}
	}
	return enabled
}

// DeriveArchived reports whether an attempt has been taken off the board. Archive
// is board-membership ("is this on my board"), a separate axis from the lifecycle
// State — a finished Done attempt and an abandoned Running one are equally
// archivable, and archiving neither closes nor reopens an attempt. It mirrors
// DeriveEnabled exactly: the last archive/unarchive event wins and the default is
// un-archived, so an `unarchive` brings a card back with nothing destroyed (the log
// is immutable; only this derived bit flips). The sentiment of an archive — accepted
// (a Done card's green tick) vs abandoned (an active card's grey cross) — rides on
// the archive event's Outcome field, not on this bit: both are the same archive
// axis, distinguished only for metrics.
func DeriveArchived(events []event.Event) bool {
	archived := false
	for _, e := range events {
		switch e.Type {
		case "archive":
			archived = true
		case "unarchive":
			archived = false
		}
	}
	return archived
}

// PromotionStatus is the latest recorded promotion outcome for one environment
// (drv-043): the Commit the promotion verified and whether its qa passed. It is a
// new orthogonal projection of the log — like DeriveEnabled/DeriveArchived — not a
// State: a promotion informs the human's ratification decision, it never gates
// review or done. Whether the status still describes the tip (green) or has gone
// stale is a read-time comparison of Commit against the live HEAD the caller makes
// (the same staleness discipline the pyramid badge uses), so this fold stays pure.
type PromotionStatus struct {
	Commit  string // the HEAD commit the promotion verified
	Outcome string // "pass" | "fail" — the qa verdict
	// InProgress marks a check that has recorded a `promotion-check` started marker
	// with no terminal verdict yet (drv-049). It is the durable, server-rendered twin
	// of the board spinner: while true the chip spins from server state, so the 3s
	// morph poll keeps redrawing it instead of reconciling a transient client class
	// away. A later `promotion-result` (pass/fail) or a `promotion-check` cleared
	// marker (the blocked/env-fault path) clears it.
	InProgress bool
	// StartedAt is the live started marker's recorded timestamp (drv-049), so a
	// presentation caller can treat an abandoned marker (a check whose process died
	// before recording a terminal/cleared event) as cleared past a TTL rather than
	// pinning a spinner forever. Zero when not in progress.
	StartedAt time.Time
}

// DerivePromotions folds an attempt's `promotion-result` and `promotion-check`
// events into the latest status per environment (drv-043, extended drv-049). It
// mirrors DeriveEnabled/DeriveArchived: a pure projection over the append-only log,
// last-event-wins, defaulting to the empty map when nothing has been recorded. The
// map is keyed by the event's Environment; an event with a blank Environment is
// ignored (it names no environment to key on).
//
// A `promotion-result` sets the latest Commit/Outcome and clears any in-progress
// marker (it IS the terminal verdict). A `promotion-check` is the drv-049 durable
// spinner marker: Outcome `started` opens the in-progress state (recording the
// commit being checked and the marker's timestamp); any other `promotion-check`
// outcome (`cleared`) closes it without disturbing the last recorded verdict — so a
// blocked check that ran after a prior pass settles back to that pass, not to none.
//
// The returned Commit/Outcome/InProgress let a presentation caller render a per-env
// chip — spinning while InProgress, else green when Outcome is pass and Commit ==
// HEAD, stale at an older commit, failed when Outcome is fail — beside the Review badge.
func DerivePromotions(events []event.Event) map[string]PromotionStatus {
	out := map[string]PromotionStatus{}
	for _, e := range events {
		env := strings.TrimSpace(e.Environment)
		if env == "" {
			continue
		}
		switch e.Type {
		case "promotion-result":
			// A terminal verdict: update the recorded commit/outcome and clear any
			// pending in-progress marker.
			s := out[env]
			s.Commit, s.Outcome = e.Commit, e.Outcome
			s.InProgress, s.StartedAt = false, time.Time{}
			out[env] = s
		case "promotion-check":
			s := out[env]
			if strings.TrimSpace(e.Outcome) == "started" {
				// Open the in-progress state WITHOUT touching the last recorded
				// Commit/Outcome: if this check is later abandoned and reconciled past
				// the TTL, the chip must fall back to the genuine prior verdict, never
				// to a green derived from the un-finished check's start commit.
				s.InProgress, s.StartedAt = true, e.TS
			} else {
				// "cleared" (blocked/env-fault/abandoned): close the in-progress state,
				// leaving the last recorded verdict untouched.
				s.InProgress, s.StartedAt = false, time.Time{}
			}
			out[env] = s
		}
	}
	return out
}

// LoadAttempt reads one attempt's log + provenance + the ticket spec identity and
// derives its state.
func LoadAttempt(root store.Root, ticket, id string) (Attempt, error) {
	events, err := ticketlog.Read(root, ticket, id)
	if err != nil {
		return Attempt{}, err
	}
	spec, err := loadSpecMeta(root.SpecPath(ticket))
	if err != nil {
		return Attempt{}, err
	}
	am, err := attempt.LoadMeta(root, ticket, id)
	if err != nil {
		return Attempt{}, err
	}
	title := spec.Title
	if title == "" {
		title = ticket
	}
	ticketType, err := NormalizeType(spec.Type)
	if err != nil {
		return Attempt{}, fmt.Errorf("ticket %s: %w", ticket, err)
	}
	state, open := deriveTyped(events, ticketType)
	return Attempt{
		Ticket: ticket, ID: id, Title: title, Type: ticketType, Assignee: spec.Assignee,
		Tool: am.Tool, Model: am.Model, Repo: am.Repo, Base: am.Base,
		Overlay: am.Overlay, OverlayCommit: am.OverlayCommit,
		State: state, Enabled: DeriveEnabled(events), Archived: DeriveArchived(events),
		Supervision: DeriveSupervision(events),
		Events:      events, OpenEscalations: open,
		Metrics: am.Metrics,
	}, nil
}

// LoadAll loads every attempt of every ticket under the root, sorted by ticket
// then attempt id. Each returned Attempt is one board card.
func LoadAll(root store.Root) ([]Attempt, error) {
	tickets, err := root.ListTickets()
	if err != nil {
		return nil, err
	}
	var out []Attempt
	for _, ticket := range tickets {
		ids, err := root.ListAttempts(ticket)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			a, err := LoadAttempt(root, ticket, id)
			if err != nil {
				return nil, err
			}
			out = append(out, a)
		}
	}
	return out, nil
}

func loadSpecMeta(specPath string) (SpecMeta, error) {
	block, ok, err := specFrontmatter(specPath)
	if err != nil || !ok {
		return SpecMeta{}, err
	}
	var m SpecMeta
	if err := yaml.Unmarshal([]byte(block), &m); err != nil {
		return SpecMeta{}, fmt.Errorf("parse spec frontmatter: %w", err)
	}
	return m, nil
}

// specFrontmatter returns the YAML text between a spec.md's leading `---` fences.
// ok is false (with a nil error) when the file is missing or opens straight into
// prose with no frontmatter — the tolerant framing shared by every spec reader:
// a doc without frontmatter simply carries no metadata, it is not an error.
func specFrontmatter(specPath string) (block string, ok bool, err error) {
	data, err := os.ReadFile(specPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read spec: %w", err)
	}
	s := string(data)
	if !strings.HasPrefix(s, "---\n") {
		return "", false, nil
	}
	rest := s[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", false, nil
	}
	return rest[:end], true, nil
}

// RenderState renders the generated per-attempt state.md projection. It is a
// projection of the log and must never be read back as truth.
func RenderState(a Attempt, now time.Time) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "ticket: %s\n", a.Ticket)
	fmt.Fprintf(&b, "attempt: %s\n", a.ID)
	fmt.Fprintf(&b, "state: %s\n", a.State)
	fmt.Fprintf(&b, "enabled: %t\n", a.Enabled)
	fmt.Fprintf(&b, "open_escalations: %d\n", len(a.OpenEscalations))
	fmt.Fprintf(&b, "events: %d\n", len(a.Events))
	fmt.Fprintf(&b, "generated: %s\n", now.UTC().Format(time.RFC3339))
	b.WriteString("---\n\n")
	b.WriteString("<!-- GENERATED by `draiver status` — do not edit. Projection of the log. -->\n\n")
	fmt.Fprintf(&b, "# %s / %s — %s\n\n", a.Ticket, a.ID, a.Title)
	fmt.Fprintf(&b, "**State:** %s  ·  **Supervision:** %s\n\n", a.State, enabledLabel(a.Enabled))
	if len(a.OpenEscalations) > 0 {
		b.WriteString("## Open escalations\n\n")
		for _, e := range a.OpenEscalations {
			fmt.Fprintf(&b, "- #%d: %s\n", e.Seq, firstLine(e.Body))
		}
		b.WriteString("\n")
	}
	if len(a.Events) > 0 {
		last := a.Events[len(a.Events)-1]
		fmt.Fprintf(&b, "**Last activity:** #%d %s by %s at %s\n",
			last.Seq, last.Type, last.Actor, last.TS.UTC().Format(time.RFC3339))
	}
	return []byte(b.String())
}

// enabledLabel renders the supervision axis for human projections.
func enabledLabel(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
