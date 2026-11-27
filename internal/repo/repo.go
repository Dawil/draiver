// Package repo is draiver's in-process data-access gateway: the one mid-level
// library that composes store/ticketlog/project/event/attempt into the typed
// operations both the CLI verbs (cmd/) and the webui (internal/web) perform on the
// data folder. It sits ABOVE the pure primitives (store.Root path helpers,
// ticketlog.Read/Append, project.Derive*/LoadAttempt, event.ValidateLink) and
// reuses them — it does not replace them.
//
// A Repo holds a resolved data root and the acting identity, folding actor
// stamping, append-time link validation, and each verb's pre-append checks into a
// single implementation of every write. So a board-authored and a terminal-
// authored event are byte-identical, and there is exactly one code path per write —
// a function, not a subprocess. Actor resolution is a constructor param
// (human:$USER for the CLI, human:webui/configured for the server), not a package
// global.
//
// Scope is the ctl-verb + webui authoring gateway. The supervisor daemon and
// agent-session subsystems (internal/reconcile, gate, watch, limit, completion)
// emit their own operational events with the daemon's own actor; those sit beside
// this package over the same primitives, not behind it.
package repo

import (
	"fmt"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/config"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// Repo is the resolved (root, actor) handle every operation folds through.
type Repo struct {
	root  store.Root
	actor string
}

// New builds a gateway bound to a data root and the acting identity. The actor is
// stamped on every authored event whose own Actor is unset — human:$USER for the
// CLI, human:webui or a configured identity for the server.
func New(root store.Root, actor string) *Repo {
	return &Repo{root: root, actor: actor}
}

// Root is the bound data root, for callers that still need the pure path layer.
func (r *Repo) Root() store.Root { return r.root }

// Actor is the identity stamped on authored events.
func (r *Repo) Actor() string { return r.actor }

// AppendAt appends e to an already-resolved (ticket, attempt): it checks the
// attempt exists, validates any review links against the append-time safety floor
// (the hardcoded {http,https} scheme allowlist plus the optional per-deployment
// host allowlist) before the single write, stamps the actor when e.Actor is unset,
// and appends. It is the shared core every typed write folds through — the
// in-process replacement for cmd's appendEventAt. Config is loaded only when links
// are present, so a link-less append pays nothing.
func (r *Repo) AppendAt(ticket, att string, e event.Event) (event.Event, error) {
	if !r.root.AttemptExists(ticket, att) {
		return event.Event{}, fmt.Errorf("attempt %s/%s not found", ticket, att)
	}
	// A supersedes edge must name an existing event on THIS attempt — else the fold
	// (internal/kb) would carry a dangling retirement. The log read is paid only when
	// the append actually carries a supersedes edge, mirroring the link-check guard.
	if len(e.Supersedes) > 0 {
		events, err := ticketlog.Read(r.root, ticket, att)
		if err != nil {
			return event.Event{}, err
		}
		exists := make(map[int]bool, len(events))
		for _, ev := range events {
			exists[ev.Seq] = true
		}
		for _, s := range e.Supersedes {
			if !exists[s] {
				return event.Event{}, fmt.Errorf("--supersedes %d: no such event on %s/%s", s, ticket, att)
			}
		}
	}
	if len(e.Links) > 0 {
		cfg, err := config.Load("")
		if err != nil {
			return event.Event{}, err
		}
		for _, l := range e.Links {
			if err := event.ValidateLink(l, cfg.ReviewLinkHosts); err != nil {
				return event.Event{}, fmt.Errorf("invalid --link %s=%s: %w", l.Rel, l.Href, err)
			}
		}
	}
	if e.Actor == "" {
		e.Actor = r.actor
	}
	return ticketlog.Append(r.root, ticket, att, e)
}

// AppendTyped is the generic recorder behind `draiver log`: it appends a typed
// event (note/gotcha/decision/…, with optional refs/artefacts/links) to an
// already-resolved (ticket, attempt) through the shared write core.
func (r *Repo) AppendTyped(ticket, att string, e event.Event) (event.Event, error) {
	return r.AppendAt(ticket, att, e)
}

// Done records the terminal `done` event closing an attempt.
func (r *Repo) Done(ticket, att, body string) (event.Event, error) {
	return r.AppendAt(ticket, att, event.Event{Type: "done", Body: body})
}

// Enable opts an attempt into daemon supervision (the durable `enable` event `ctl
// up` honours). Disable parks it.
func (r *Repo) Enable(ticket, att string) (event.Event, error) {
	return r.setEnabled(ticket, att, true)
}

// Disable records that an attempt should leave the supervised fleet.
func (r *Repo) Disable(ticket, att string) (event.Event, error) {
	return r.setEnabled(ticket, att, false)
}

// setEnabled appends the enable/disable lifecycle event, with the same body copy
// the CLI verb writes so a board- and a terminal-authored toggle are identical.
func (r *Repo) setEnabled(ticket, att string, enable bool) (event.Event, error) {
	typ, verb := "disable", "disabled"
	if enable {
		typ, verb = "enable", "enabled"
	}
	return r.AppendAt(ticket, att, event.Event{
		Type: typ,
		Body: fmt.Sprintf("Supervision %s for %s/%s.", verb, ticket, att),
	})
}

// Supervision records a Capability's coordinator supervision mode as a
// `supervision` control event (the mode rides on Outcome, like archive's
// sentiment). The caller validates the mode before calling.
func (r *Repo) Supervision(ticket, att string, mode project.Supervision) (event.Event, error) {
	return r.AppendAt(ticket, att, event.Event{
		Type:    "supervision",
		Outcome: string(mode),
		Body:    fmt.Sprintf("Coordinator supervision set to %s for %s/%s.", mode, ticket, att),
	})
}

// Resolve answers an open escalation: it re-checks that seq names an escalation on
// this attempt (the CLI's own pre-append validation), then appends the resolution
// referencing it. Escalation and resolution together form one durable artefact.
func (r *Repo) Resolve(ticket, att string, seq int, answer string) (event.Event, error) {
	if err := r.checkEscalation(ticket, att, seq); err != nil {
		return event.Event{}, err
	}
	return r.AppendAt(ticket, att, event.Event{
		Type: "resolution",
		Refs: []int{seq},
		Body: answer,
	})
}

// ResolveBy is the downward-resolution flow drvctl-050 adds to the `wants:` edge:
// a parent Capability P answers a child's open escalation, authorized *by the edge
// itself*. It errors and writes nothing unless P's spec.md `wants:` names the child
// (edge-authorised via LoadEdges) — the same authorisation the reverse index
// carries. On success it appends a resolution to the CHILD's log referencing
// escalation #seq, but stamped with a distinct `parent:<P>` provenance actor (not
// a human/agent identity), so `log`/`brief` show the parent, not a human, closed
// the loop.
//
// Two bounds fall out for free. First, unblock ≠ ratify: ResolveBy only ever
// writes a `resolution` event, so a parent structurally cannot mark a child
// Review→Done — the scoped verb grants no new event type. Second, the child
// attempt resolves exactly as a plain resolve does (the caller passes the child's
// resolved attempt), so `--by` stays consistent with the unscoped verb.
func (r *Repo) ResolveBy(parent, child, att string, seq int, answer string) (event.Event, error) {
	edges, err := project.LoadEdges(r.root, parent)
	if err != nil {
		return event.Event{}, err
	}
	if !wants(edges.Wants, child) {
		return event.Event{}, fmt.Errorf("%s does not want %s — not authorized", parent, child)
	}
	if err := r.checkEscalation(child, att, seq); err != nil {
		return event.Event{}, err
	}
	return r.AppendAt(child, att, event.Event{
		Type:  "resolution",
		Refs:  []int{seq},
		Body:  answer,
		Actor: "parent:" + parent,
	})
}

// LogBy is the downward-direction flow drvctl-054 adds to the `wants:` edge — the
// `log` sibling of ResolveBy. A parent Capability P pushes durable direction/context
// into a child it `wants:`, authorized *by the edge itself*: this is how a manager
// "assigns work" (enabled children + log --by direct + resolve --by unblock). It
// errors and writes nothing unless P's spec.md `wants:` names the child
// (edge-authorised via LoadEdges — the same check ResolveBy gates on). On success it
// appends the typed fact to the CHILD's log, stamped with a `parent:<P>` provenance
// actor (not a human/agent identity), so `log`/`brief` show the parent directed it.
//
// The bright line is uniform with ResolveBy and enforced here, not left to the
// caller: an edge-authorised `log --by` may only write a non-control fact
// (gotcha/decision/note/context/…) — never a `review` or `done`, nor any other
// verb-owned lifecycle event (see forbiddenEdgeLogType). direct-or-unblock ≠ ratify:
// a parent structurally cannot mark a child Review→Done, because the scoped verb
// grants no lifecycle event type. The type check runs before the edge load, so a
// forbidden type is refused without touching the data root.
func (r *Repo) LogBy(parent, child, att string, e event.Event) (event.Event, error) {
	if forbiddenEdgeLogType(e.Type) {
		return event.Event{}, fmt.Errorf("log --by cannot write a %q — edge-authorised writes are facts, never lifecycle events (direct ≠ ratify)", e.Type)
	}
	edges, err := project.LoadEdges(r.root, parent)
	if err != nil {
		return event.Event{}, err
	}
	if !wants(edges.Wants, child) {
		return event.Event{}, fmt.Errorf("%s does not want %s — not authorized", parent, child)
	}
	e.Actor = "parent:" + parent
	return r.AppendAt(child, att, e)
}

// forbiddenEdgeLogType reports whether t is a control/lifecycle event type an
// edge-authorised `log --by` must never write. The bright line (drvctl-054, uniform
// with resolve --by): edge-authorised writes are facts and resolutions only — the
// ratification acts {review, done} and the other verb-owned lifecycle events are
// off-limits, so a parent can direct and unblock a child but never ratify its
// Review→Done or bypass a sibling verb (e.g. forging a `resolution` that dodges the
// escalation-ref check). `decision` is deliberately NOT here: it is a genuine
// log-fact — a redirect — even though logging one can reopen a Review; directing more
// work is the opposite of ratifying.
func forbiddenEdgeLogType(t string) bool {
	switch t {
	case "review", "done",
		"created", "escalation", "resolution",
		"enable", "disable", "supervision",
		"archive", "unarchive",
		"test-result", "woken-by":
		return true
	}
	return false
}

// checkEscalation is the shared pre-append validation both resolve flows fold
// through: seq must name an event on the attempt, and that event must be an open
// escalation type. It reads the log but writes nothing, so a failed check leaves
// the log untouched (the "errors and writes nothing" guarantee).
func (r *Repo) checkEscalation(ticket, att string, seq int) error {
	events, err := ticketlog.Read(r.root, ticket, att)
	if err != nil {
		return err
	}
	var found *event.Event
	for i := range events {
		if events[i].Seq == seq {
			found = &events[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("no event #%d on %s/%s", seq, ticket, att)
	}
	if found.Type != "escalation" {
		return fmt.Errorf("event #%d on %s/%s is a %q, not an escalation", seq, ticket, att, found.Type)
	}
	return nil
}

// wants reports whether a spec's `wants:` id set names child — the edge-authorisation
// check ResolveBy gates on.
func wants(list []string, child string) bool {
	for _, w := range list {
		if w == child {
			return true
		}
	}
	return false
}

// ArchiveResult reports what an Archive/Unarchive did: the written event and, for
// archive, the resolved sentiment; NoOp is true when the attempt was already in
// the target board-membership state and nothing was written.
type ArchiveResult struct {
	Event   event.Event
	Outcome string
	NoOp    bool
}

// Archive takes an attempt off the board (an `archive` event, last-wins under
// DeriveArchived) without touching its lifecycle State. outcome is the sentiment:
// pass "accepted"/"abandoned" to force it, or "" to derive it from State
// (Done→accepted, else abandoned) exactly as the board does. Archiving an
// already-archived attempt is a reported no-op — the single implementation of
// "what an archive is", shared by the CLI verb and the board's tick/cross.
func (r *Repo) Archive(ticket, att, outcome string) (ArchiveResult, error) {
	a, err := project.LoadAttempt(r.root, ticket, att)
	if err != nil {
		return ArchiveResult{}, err
	}
	if a.Archived {
		return ArchiveResult{NoOp: true}, nil
	}
	if outcome == "" {
		outcome = ArchiveOutcome(a.State)
	}
	e, err := r.AppendAt(ticket, att, event.Event{
		Type:    "archive",
		Outcome: outcome,
		Body:    ArchiveBody(outcome),
	})
	if err != nil {
		return ArchiveResult{}, err
	}
	return ArchiveResult{Event: e, Outcome: outcome}, nil
}

// Unarchive returns an archived attempt to the board. It carries no sentiment.
// Unarchiving an attempt already on the board is a reported no-op.
func (r *Repo) Unarchive(ticket, att string) (ArchiveResult, error) {
	a, err := project.LoadAttempt(r.root, ticket, att)
	if err != nil {
		return ArchiveResult{}, err
	}
	if !a.Archived {
		return ArchiveResult{NoOp: true}, nil
	}
	e, err := r.AppendAt(ticket, att, event.Event{
		Type: "unarchive",
		Body: "Unarchived and returned to the board.",
	})
	if err != nil {
		return ArchiveResult{}, err
	}
	return ArchiveResult{Event: e}, nil
}

// ArchiveOutcome derives the archive sentiment from lifecycle State, mirroring the
// board's archiveAction: a finished (Done) attempt is accepted, any active one
// (Running/Pending/Needs me/Review) is abandoned. It maps to the exact Outcome
// strings the board and the CLI write so their archives are indistinguishable in
// the log and to metrics.
func ArchiveOutcome(s project.State) string {
	if s == project.Done {
		return "accepted"
	}
	return "abandoned"
}

// ArchiveBody is the human-readable body stamped on an archive event, keyed off
// the sentiment. It is the single copy both the CLI verb and the webui write; the
// machine-readable truth is the event's Outcome field.
func ArchiveBody(outcome string) string {
	if outcome == "accepted" {
		return "Accepted and archived from the board."
	}
	return "Closed and archived from the board."
}

// SetRepoSettings merges a partial per-repo settings update into the global config
// (drv-011) through the gateway, so the web layer never pokes config.json directly
// any more than it pokes attempt.md — the same write invariant SetProvenance holds,
// for a different store with a broader blast radius (every attempt on the repo, not
// one). It is the shared write behind the `config repo` verb and the attempt page's
// repo-settings panel. With no field set it writes nothing and reports changed=false,
// leaving the "nothing to set" framing to the caller, exactly like SetProvenance.
// The config path is resolved from the daemon's own flag/env/default (passing ""),
// matching every other config read this gateway folds through.
func (r *Repo) SetRepoSettings(repoPath string, upd config.RepoSettingsUpdate) (bool, error) {
	return config.SetRepoSettings("", repoPath, upd)
}

// SetOverlayDir sets the global overlay_dir (drv-041) through the gateway, the one
// global config knob the web settings UI writes. Like SetRepoSettings it folds through
// the daemon's own config path (passing "") and merge-preserves every other key; an
// empty dir clears the folder lookup. changed=false means the value was already set.
func (r *Repo) SetOverlayDir(dir string) (bool, error) {
	return config.SetOverlayDir("", dir)
}

// RepoSettings resolves a repo's effective settings (per-repo → global → builtin)
// by loading the global config through the gateway. An empty resolved field hands
// the builtin back to the caller (the repo's current branch, the pyramid's top rung).
func (r *Repo) RepoSettings(repoPath string) (config.Resolved, error) {
	cfg, err := config.Load("")
	if err != nil {
		return config.Resolved{}, err
	}
	return cfg.RepoSettings(repoPath), nil
}

// SyncCodebases registers every repo path an attempt records, plus every key of the
// config's `repos`, as a codebase (drv-069), and returns the registry with each
// normalized path's attempt count. It is the implicit registration `draiver codebase
// ls` performs, shared with the web's codebase pages (drvweb-032) so neither writes
// codebases.json by hand. A config that fails to load just contributes no paths.
func (r *Repo) SyncCodebases() (codebase.Registry, map[string]int, error) {
	counts, err := codebase.RecordedPaths(r.root)
	if err != nil {
		return codebase.Registry{}, nil, err
	}
	paths := make([]string, 0, len(counts))
	for p := range counts {
		paths = append(paths, p)
	}
	if cfg, err := config.Load(""); err == nil {
		for p := range cfg.Repos {
			paths = append(paths, p)
		}
	}
	reg, _, err := codebase.Sync(r.root, paths)
	return reg, counts, err
}

// LoadAttempt loads one attempt's derived state and event log.
func (r *Repo) LoadAttempt(ticket, att string) (project.Attempt, error) {
	return project.LoadAttempt(r.root, ticket, att)
}

// ReadLog returns an attempt's raw event log.
func (r *Repo) ReadLog(ticket, att string) ([]event.Event, error) {
	return ticketlog.Read(r.root, ticket, att)
}

// LoadBoard loads every attempt and the fleet-wide dependency edges — the raw
// material the webui shapes into board columns and the CLI's status view prints.
// The board/derive shaping stays in the caller; the load lives here.
func (r *Repo) LoadBoard() ([]project.Attempt, map[string]project.Edges, error) {
	attempts, err := project.LoadAll(r.root)
	if err != nil {
		return nil, nil, err
	}
	edges, err := project.LoadAllEdges(r.root)
	if err != nil {
		return nil, nil, err
	}
	return attempts, edges, nil
}
