// Package ledgermigrate retires the drv-037 belief store (drv-075): it turns each
// `type: codebase` ledger into an investigation on the matching codebase, so what
// the ledger holds is carried forward as proposals rather than thrown away.
//
// For each ledger it collects the **live** beliefs (the internal/kb fold over each
// of the ledger's attempts, superseded facts excluded), creates one investigation
// whose framing lists them, records a marker note on the ledger naming that
// investigation, and archives every attempt of the ledger. Nothing is deleted:
// the ledger's logs stay on disk and auditable. The investigation is created, not
// started; a human triggers it.
//
// Running it again does nothing new: a ledger carrying the marker is skipped
// (any attempt left un-archived by an interrupted run is archived then).
package ledgermigrate

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/kb"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/repo"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// MarkerTag tags the note a migration leaves on a ledger's defining attempt. Its
// presence is what makes a rerun a no-op.
const MarkerTag = "ledger-migrated"

// beliefTypes are the event types a ledger's beliefs were recorded as. Control
// events (created, enable, archive, …), test results and open questions are not
// beliefs about the codebase.
var beliefTypes = map[string]bool{"decision": true, "gotcha": true, "note": true, "resolution": true}

// Options carries what the migration needs from its caller.
type Options struct {
	// Actor attributes the marker and archive events and the investigation.
	Actor string
	// Codebase maps a ledger's repo path to its codebase, registering it if new.
	Codebase func(repoPath string) (codebase.Codebase, error)
	// Base is the base branch for the investigation's worktree ("" is allowed).
	Base func(repoPath string) string
	// Snapshot is the metrics snapshot the investigation records at creation.
	Snapshot func(codebase.Codebase) investigation.Snapshot
	// DryRun reports what would happen without writing anything.
	DryRun bool
}

// Belief is one live fact carried from a ledger into an investigation.
type Belief struct {
	Attempt string
	kb.Fact
}

// Result is what happened to one ledger.
type Result struct {
	Ledger        string
	Title         string
	Codebase      string // the codebase ID, when resolved
	Investigation string // `<cb-id>@<n>`; set when created (or found via the marker)
	Beliefs       []Belief
	// AlreadyMigrated is true when the ledger carried the marker: nothing new was created.
	AlreadyMigrated bool
	// Archived lists the attempts this run archived.
	Archived []string
	// Skipped says why a ledger could not be migrated (it is left untouched).
	Skipped string
}

// Run migrates every ledger under root, in ticket order.
func Run(root store.Root, opts Options) ([]Result, error) {
	if opts.Codebase == nil || opts.Snapshot == nil {
		return nil, errors.New("ledgermigrate: Codebase and Snapshot are required")
	}
	tickets, err := root.ListTickets()
	if err != nil {
		return nil, err
	}
	var out []Result
	for _, t := range tickets {
		ok, err := project.IsRetiredLedgerSpec(root, t)
		if err != nil {
			return out, fmt.Errorf("ledgermigrate: %s: %w", t, err)
		}
		if !ok {
			continue
		}
		r, err := migrate(root, t, opts)
		if err != nil {
			return out, fmt.Errorf("ledgermigrate: %s: %w", t, err)
		}
		out = append(out, r)
	}
	return out, nil
}

func migrate(root store.Root, ticket string, opts Options) (Result, error) {
	res := Result{Ledger: ticket}
	ids, err := root.ListAttempts(ticket)
	if err != nil {
		return res, err
	}
	if len(ids) == 0 {
		res.Skipped = "the ledger has no attempts"
		return res, nil
	}
	defining, err := project.LoadAttempt(root, ticket, ids[0])
	if err != nil {
		return res, err
	}
	res.Title = defining.Title

	if inv, ok := marker(defining.Events); ok {
		res.AlreadyMigrated, res.Investigation = true, inv
		return res, archiveAll(root, ticket, ids, opts, &res)
	}

	for _, id := range ids {
		events, err := ticketlog.Read(root, ticket, id)
		if err != nil {
			return res, err
		}
		for _, f := range kb.Fold(events).Live() {
			if beliefTypes[f.Type] && strings.TrimSpace(f.Body) != "" {
				res.Beliefs = append(res.Beliefs, Belief{Attempt: id, Fact: f})
			}
		}
	}

	repoPath := strings.TrimSpace(defining.Repo)
	if repoPath == "" {
		res.Skipped = "the ledger's defining attempt records no repo, so it maps to no codebase"
		return res, nil
	}
	cb, err := opts.Codebase(repoPath)
	if err != nil {
		return res, fmt.Errorf("resolve codebase for %s: %w", repoPath, err)
	}
	res.Codebase = cb.ID
	if opts.DryRun {
		return res, nil
	}

	base := ""
	if opts.Base != nil {
		base = opts.Base(cb.Path)
	}
	c, err := investigation.Create(root, investigation.New{
		Codebase: cb,
		Title:    Title(ticket, len(res.Beliefs)),
		Spec:     Framing(ticket, defining.Title, res.Beliefs),
		Base:     base,
		Actor:    opts.Actor,
		Snapshot: opts.Snapshot(cb),
	})
	if err != nil {
		return res, err
	}
	res.Investigation = c.Address()

	if _, err := ticketlog.Append(root, ticket, ids[0], event.Event{
		Type:  "note",
		Actor: opts.Actor,
		Tags:  []string{MarkerTag},
		Body: fmt.Sprintf("Migrated to investigation %s: %d live belief(s) carried forward\n\n"+
			"The belief store is retired (drv-075). This ledger's live beliefs are the starting input of "+
			"investigation `%s`, which proposes promoting each into the repo or dropping it. "+
			"The ledger is archived; its log stays here, auditable.\n", res.Investigation, len(res.Beliefs), res.Investigation),
	}); err != nil {
		return res, err
	}
	return res, archiveAll(root, ticket, ids, opts, &res)
}

// marker finds the migration note on a ledger's defining attempt and returns the
// investigation address it names.
func marker(events []event.Event) (string, bool) {
	for _, e := range events {
		if e.Type != "note" || !slices.Contains(e.Tags, MarkerTag) {
			continue
		}
		inv := strings.TrimPrefix(kb.Headline(e.Body), "Migrated to investigation ")
		if i := strings.Index(inv, ":"); i >= 0 {
			inv = inv[:i]
		}
		return inv, true
	}
	return "", false
}

func archiveAll(root store.Root, ticket string, ids []string, opts Options, res *Result) error {
	if opts.DryRun {
		return nil
	}
	r := repo.New(root, opts.Actor)
	for _, id := range ids {
		a, err := r.Archive(ticket, id, "accepted")
		if err != nil {
			return err
		}
		if !a.NoOp {
			res.Archived = append(res.Archived, id)
		}
	}
	return nil
}

// Title is the migrated investigation's one-line framing.
func Title(ledger string, n int) string {
	return fmt.Sprintf("Promote or drop the %d live belief(s) of retired codebase ledger %s", n, ledger)
}

// Framing is the migrated investigation's starting input: the instruction, then
// every live belief with its provenance and full body.
func Framing(ledger, title string, beliefs []Belief) string {
	var b strings.Builder
	name := "`" + ledger + "`"
	if title != "" && title != ledger {
		name += fmt.Sprintf(" (%q)", title)
	}
	fmt.Fprintf(&b, "Starting input: the live beliefs of codebase ledger %s, migrated when the belief store "+
		"was retired (drv-075). Codebase knowledge belongs in the repo: AGENTS.md, docs, code comments, "+
		"CLI errors, hooks.\n\n", name)
	b.WriteString("For each belief below, decide whether to **promote** it into the repo (say where, and what " +
		"the change is) or **drop** it (stale, wrong, or not worth carrying), with the evidence for your call. " +
		"Raise each promotion with `draiver propose`; if nothing is worth promoting, record that with " +
		"`draiver propose --none`. " +
		"The ledger's full log is still readable: `draiver recall " + ledger + "@<attempt> --all`.\n\n")
	fmt.Fprintf(&b, "### Live beliefs (%d)\n", len(beliefs))
	if len(beliefs) == 0 {
		b.WriteString("\nNone: the ledger held no live beliefs. Record `draiver propose --none` unless the codebase's history suggests otherwise.\n")
	}
	for i, f := range beliefs {
		fmt.Fprintf(&b, "\n#### %d. %s %s@%s #%d", i+1, f.Type, ledger, f.Attempt, f.Seq)
		if len(f.Tags) > 0 {
			fmt.Fprintf(&b, " [%s]", strings.Join(f.Tags, ", "))
		}
		fmt.Fprintf(&b, " — %s\n\n%s\n", f.Headline, strings.TrimSpace(f.Body))
	}
	return b.String()
}
