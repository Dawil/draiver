// Package investigation creates investigations (drv-071): attempts on a codebase
// that turn its history into proposals, the inverse of an attempt turning a spec
// into a diff.
//
// An investigation is stored as an ordinary attempt, so the log, hash chain,
// worktree, park/escalate, fork and metrics machinery all apply unchanged. Its
// container "ticket" is the codebase ID: `<data>/<cb-id>/spec.md` is written once,
// with `type: investigation`, and each investigation is `<cb-id>/attempts/<n>`,
// addressed `<cb-id>@<n>`. The cb- prefix is reserved for codebase IDs (drv-069),
// so a container can never collide with a ticket.
//
// The creation event is the attempt's genesis `created` event. Its body records
// the human's framing and a summary of the codebase metrics snapshot. The full
// snapshot is the event's artefact, SnapshotArtefact.
package investigation

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/store"
)

// SnapshotArtefact is the creation event's artefact: the full metrics snapshot.
const SnapshotArtefact = "metrics-snapshot.json"

// TouchRateUnavailable is recorded while no touch-rate metric exists (drv-070).
const TouchRateUnavailable = "not available: the touch-rate metric (drv-070) is not implemented in this draiver build"

// Snapshot is what the investigation saw of its codebase when it was created.
type Snapshot struct {
	Taken    time.Time `json:"taken"`
	Codebase struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	} `json:"codebase"`
	// TouchRate is the drv-070 touch rate; nil until that metric exists, with
	// TouchRateNote saying why.
	TouchRate     *float64 `json:"touch_rate"`
	TouchRateNote string   `json:"touch_rate_note,omitempty"`
	// Metrics is the `draiver metrics --codebase <path> --json --stored` report,
	// verbatim. Nil when it couldn't be computed, with MetricsError saying why.
	Metrics      json.RawMessage `json:"metrics"`
	MetricsError string          `json:"metrics_error,omitempty"`
	// Summary is a short human reading of Metrics for the event body.
	Summary string `json:"-"`
}

// New is what `draiver investigation new` creates an investigation from.
type New struct {
	Codebase codebase.Codebase
	// Title and Spec are the optional human framing (like `draiver new`'s --title
	// and --spec): a one-line question or focus, and a longer body.
	Title, Spec string
	Tool, Model string
	Base        string
	Actor       string
	Snapshot    Snapshot
}

// Created is a new investigation's identity.
type Created struct {
	Codebase string // the codebase ID, i.e. the container ticket
	Attempt  string // the on-disk attempt id, e.g. 0001
}

// Address is the investigation's `<codebase-id>@<n>` address.
func (c Created) Address() string { return c.Codebase + "@" + attempt.Short(c.Attempt) }

// IsContainer reports whether ticket is an investigation container.
func IsContainer(root store.Root, ticket string) bool {
	if !strings.HasPrefix(ticket, codebase.Prefix) || !root.Exists(ticket) {
		return false
	}
	t, err := specType(root, ticket)
	return err == nil && t == project.TypeInvestigation
}

// HasInvestigations reports whether a codebase ID has any investigations on disk.
func HasInvestigations(root store.Root, id string) bool {
	ids, err := root.ListAttempts(id)
	return err == nil && len(ids) > 0
}

// Create makes the next investigation on n.Codebase, writing its container on
// first use.
func Create(root store.Root, n New) (Created, error) {
	cb := n.Codebase
	if cb.ID == "" || strings.TrimSpace(cb.Path) == "" {
		return Created{}, errors.New("investigation: a registered codebase is required")
	}
	if err := ensureContainer(root, cb); err != nil {
		return Created{}, err
	}
	snap, err := json.MarshalIndent(n.Snapshot, "", "  ")
	if err != nil {
		return Created{}, fmt.Errorf("investigation: encode snapshot: %w", err)
	}
	m, err := attempt.Create(root, cb.ID, attempt.New{
		Tool: n.Tool, Model: n.Model, Repo: cb.Path, Base: n.Base, Actor: n.Actor,
		Artefacts: map[string][]byte{SnapshotArtefact: append(snap, '\n')},
		Body:      func(id string) string { return creationBody(cb, id, n) },
	})
	if err != nil {
		return Created{}, err
	}
	return Created{Codebase: cb.ID, Attempt: m.ID}, nil
}

// ensureContainer writes <cb-id>/spec.md once. An existing dir must already be an
// investigation container: anything else under a cb- name is refused rather than
// retyped.
func ensureContainer(root store.Root, cb codebase.Codebase) error {
	if root.Exists(cb.ID) {
		t, err := specType(root, cb.ID)
		if err != nil {
			return err
		}
		if t != project.TypeInvestigation {
			return fmt.Errorf("investigation: %s exists under %s but is a %q ticket, not an investigation container", cb.ID, root.Dir, t)
		}
		return nil
	}
	if err := root.EnsureTicketDir(cb.ID); err != nil {
		return err
	}
	f, err := os.OpenFile(root.SpecPath(cb.ID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil // a concurrent creator wrote it
	}
	if err != nil {
		return fmt.Errorf("investigation: write container spec: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(containerSpec(cb)); err != nil {
		return fmt.Errorf("investigation: write container spec: %w", err)
	}
	return nil
}

func specType(root store.Root, ticket string) (string, error) {
	data, err := os.ReadFile(root.SpecPath(ticket))
	if err != nil {
		if os.IsNotExist(err) {
			return project.TypeTicket, nil
		}
		return "", err
	}
	s := string(data)
	rest, ok := strings.CutPrefix(s, "---\n")
	if !ok {
		return project.TypeTicket, nil
	}
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return project.TypeTicket, nil
	}
	var meta struct {
		Type string `yaml:"type"`
	}
	if err := yaml.Unmarshal([]byte(rest[:end]), &meta); err != nil {
		return "", fmt.Errorf("investigation: parse %s spec.md frontmatter: %w", ticket, err)
	}
	return project.NormalizeType(meta.Type)
}

func containerSpec(cb codebase.Codebase) string {
	return fmt.Sprintf(`---
id: %s
title: %q
type: %s
---

# Investigations of %s

This is the container for the investigations (drv-071) of codebase %s
(%s). It is written once, by the first `+"`draiver investigation new`"+`, and is
not a unit of work. Each investigation is one attempt here, addressed
`+"`%s@<n>`"+`. Its framing and the codebase metrics snapshot it started from
are in its creation event: `+"`draiver recall %s@<n> 1`"+`.
`, cb.ID, "Investigations of "+cb.ID, project.TypeInvestigation, cb.ID, "`"+cb.ID+"`", "`"+cb.Path+"`", cb.ID, cb.ID)
}

// creationBody renders the genesis event: a self-contained headline, then the
// framing and the snapshot summary.
func creationBody(cb codebase.Codebase, id string, n New) string {
	addr := Created{Codebase: cb.ID, Attempt: id}.Address()
	title := strings.TrimSpace(n.Title)
	var b strings.Builder
	if title != "" {
		fmt.Fprintf(&b, "Investigation %s started: %s\n\n", addr, title)
	} else {
		fmt.Fprintf(&b, "Investigation %s started (no framing given)\n\n", addr)
	}
	fmt.Fprintf(&b, "Codebase `%s` (`%s`), attempt `%s`", cb.ID, cb.Path, id)
	if n.Tool != "" {
		fmt.Fprintf(&b, ", tool: %s", n.Tool)
		if n.Model != "" {
			fmt.Fprintf(&b, ", model: %s", n.Model)
		}
	}
	b.WriteString(".\n\n## Framing\n\n")
	spec := strings.TrimSpace(n.Spec)
	switch {
	case title == "" && spec == "":
		b.WriteString("None given: investigate where the human, or the agents, had to supply knowledge the repo did not carry.\n")
	default:
		if title != "" {
			fmt.Fprintf(&b, "**%s**\n\n", title)
		}
		if spec != "" {
			b.WriteString(spec + "\n")
		}
	}
	b.WriteString("\n## Metrics snapshot\n\n")
	fmt.Fprintf(&b, "Taken %s.\n\n", n.Snapshot.Taken.UTC().Format(time.RFC3339))
	if n.Snapshot.TouchRate != nil {
		fmt.Fprintf(&b, "- Touch rate: %.3f\n", *n.Snapshot.TouchRate)
	} else {
		fmt.Fprintf(&b, "- Touch rate: %s\n", n.Snapshot.TouchRateNote)
	}
	if n.Snapshot.MetricsError != "" {
		fmt.Fprintf(&b, "- `draiver metrics --codebase`: not available: %s\n", n.Snapshot.MetricsError)
	} else if n.Snapshot.Summary != "" {
		fmt.Fprintf(&b, "- `draiver metrics --codebase`: %s\n", n.Snapshot.Summary)
	}
	fmt.Fprintf(&b, "\nThe full snapshot is this event's artefact, `%s`.\n", SnapshotArtefact)
	return b.String()
}
