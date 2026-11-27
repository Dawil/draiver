package cmd

import (
	"fmt"
	"strings"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/store"
)

// targetForms names both target forms; every refusal from resolveTarget quotes it
// so a mistyped target says what a well-formed one looks like (drvctl-063).
const targetForms = "a target is <ticket>[@attempt] (e.g. drv-042@0001) or <codebase-id>[@n] for an investigation (e.g. cb-draiver@1)"

// resolveTarget parses a target argument into the (ticket, attempt) pair the store
// addresses, and checks both exist. Two forms are accepted:
//
//   - <ticket>[@attempt]: an attempt of a ticket.
//   - <codebase-id>[@n]: an investigation (drv-071), stored as attempt n of the
//     codebase's investigation container, whose "ticket" is the codebase ID.
//
// The forms cannot collide: the cb- prefix is reserved for codebase IDs (drv-069),
// so a container is told from a ticket by its name and its spec type. An explicit
// @suffix wins; without one the attempt falls back to --attempt /
// $DRAIVER_ATTEMPT / the latest, so a bare codebase ID names its latest
// investigation exactly as a bare ticket names its latest attempt. `@1` is
// shorthand for 0001 in either form.
//
// It is the shared target parser across the CLI (ctl start/enable/…, fork, brief,
// log, park, messages, escalate, archive, attempt) — not ctl-specific despite its
// origin, hence the neutral name (drv-031).
func resolveTarget(root store.Root, arg string) (string, string, error) {
	ticket, att, explicit := strings.Cut(arg, "@")
	if ticket == "" || (explicit && (att == "" || strings.Contains(att, "@"))) {
		return "", "", fmt.Errorf("target %q is malformed: %s", arg, targetForms)
	}
	if !root.Exists(ticket) {
		return "", "", unknownTarget(root, ticket, arg)
	}
	isInvestigation := investigation.IsContainer(root, ticket)
	if !explicit {
		var err error
		if att, err = resolveAttempt(root, ticket); err != nil {
			if isInvestigation {
				return "", "", fmt.Errorf("codebase %s has no investigations: start one with `draiver investigation new %s`", ticket, ticket)
			}
			return "", "", err
		}
	}
	att = attempt.Canonical(root, ticket, att) // `@1` → 0001 (drv-071)
	if !root.AttemptExists(ticket, att) {
		if isInvestigation {
			return "", "", fmt.Errorf("investigation %s@%s not found%s", ticket, attempt.Short(att), knownInvestigations(root, ticket))
		}
		return "", "", fmt.Errorf("attempt %s/%s not found", ticket, att)
	}
	return ticket, att, nil
}

// unknownTarget explains a target whose ticket/codebase part names nothing on
// disk. A registered codebase with no investigations yet gets the command that
// starts one; anything else is refused naming both forms.
func unknownTarget(root store.Root, name, arg string) error {
	if strings.HasPrefix(strings.ToLower(name), codebase.Prefix) {
		if reg, err := codebase.Load(root); err == nil {
			if c, ok := reg.ByID(name); ok {
				return fmt.Errorf("codebase %s (%s) has no investigations: start one with `draiver investigation new %s`", c.ID, c.Path, c.ID)
			}
		}
		return fmt.Errorf("codebase %q not found under %s (`draiver codebase ls` lists the registered codebases): %s", name, root.Dir, targetForms)
	}
	return fmt.Errorf("ticket %q not found under %s, and it is not a codebase ID either: %s", name, root.Dir, targetForms)
}

// knownInvestigations lists a container's investigations for a not-found message.
func knownInvestigations(root store.Root, id string) string {
	ids, err := root.ListAttempts(id)
	if err != nil || len(ids) == 0 {
		return ""
	}
	addrs := make([]string, len(ids))
	for i, a := range ids {
		addrs[i] = id + "@" + attempt.Short(a)
	}
	return " (it has " + strings.Join(addrs, ", ") + ")"
}

// refuseNewInvestigationAttempt refuses a verb that would mint a new attempt on an
// investigation container by forking one: like `attempt new` (drv-071), it would
// skip the framing and metrics snapshot only `investigation new` records.
func refuseNewInvestigationAttempt(ticket, verb string) error {
	root, err := resolveRoot()
	if err != nil || !investigation.IsContainer(root, ticket) {
		return nil
	}
	return fmt.Errorf("%s would fork a new attempt on %s, which holds investigations of a codebase: run `draiver investigation new %s` instead", verb, ticket, ticket)
}
