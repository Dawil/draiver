// Package event defines the atomic, write-once unit of a ticket's log: a
// hash-chained markdown file with YAML frontmatter. An event never changes once
// written; corrections are new events.
package event

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Link is an opaque, forge-neutral hyperlink attached to an event — a review
// link: a draft PR, a merge request, a diff URL, a CI run. Rel is an
// uninterpreted free label (pr, mr, diff, ci, …) draiver uses only to pick a
// primary for display; it never parses the host or the path, and there is no
// forge-specific code anywhere. Href is the URL, validated at append time
// against a hardcoded scheme allowlist (see ValidateLink).
type Link struct {
	Rel  string `yaml:"rel"`
	Href string `yaml:"href"`
}

// Event is one entry in a ticket's append-only log. The frontmatter fields are
// persisted as YAML; Body is the markdown message beneath it.
type Event struct {
	Seq       int       `yaml:"seq"`
	Type      string    `yaml:"type"`
	TS        time.Time `yaml:"ts"`
	Actor     string    `yaml:"actor"`
	Ticket    string    `yaml:"ticket"`
	Attempt   string    `yaml:"attempt"`
	Refs      []int     `yaml:"refs,omitempty"`
	Artefacts []string  `yaml:"artefacts,omitempty"`
	Links     []Link    `yaml:"links,omitempty"`
	// Outcome is an optional sentiment carried by an event whose type has more than
	// one flavour — today only `archive` (accepted vs abandoned), so a board archive
	// records whether a human accepted a finished attempt or abandoned an unfinished
	// one without a second event type. It is omitempty, so every event that does not
	// set it (all but archive) hashes and serialises exactly as before.
	Outcome string `yaml:"outcome,omitempty"`
	// Rung and Commit carry a `test-result` event's machine-readable payload: the
	// pyramid rung that passed and the HEAD commit it passed at (drvctl-048). Both
	// omitempty, so every event that is not a test-result hashes and serialises
	// exactly as before — the same forward-compatible discipline Outcome added.
	Rung   string `yaml:"rung,omitempty"`
	Commit string `yaml:"commit,omitempty"`
	// Environment carries a `promotion-result` event's target environment (drv-043):
	// the declared `promotions:` environment whose `qa` check draiver verified, bound
	// to Commit (the exact code it verified) and Outcome (pass/fail). It is the only
	// new field the promotions axis adds, omitempty so every event that is not a
	// promotion-result hashes and serialises exactly as before — the same
	// forward-compatible discipline Rung/Commit/Outcome already use.
	Environment string `yaml:"environment,omitempty"`
	// Supersedes lists the seqs this event retires from the live set — the single
	// `supersedes` truth primitive the progressive-reveal fold (internal/kb) folds
	// over (drv-026). It is dedicated, NOT a flavour of Refs (which stays "see
	// also"), so the fold is unambiguous. Tags are opaque, agent-owned retrieval
	// labels the fold never interprets — tag drift degrades search only, never
	// truth. Both are omitempty, so every event that sets neither (all pre-drv-026
	// events) hashes and serialises exactly as before — the forward-compatible
	// discipline Outcome/Rung/Commit already use.
	Supersedes []int    `yaml:"supersedes,omitempty"`
	Tags       []string `yaml:"tags,omitempty"`
	// WokenChild and WokenSeq carry a `woken-by` activation event's
	// machine-readable payload (drvctl-051): the child ticket whose lifecycle
	// doorbell woke the parent coordinator, and the seq of that doorbell on the
	// child's log. The reconciler authors this event on the *parent's* own log at
	// wake time; one entry serves three consumers — dedup (a handled doorbell has a
	// matching activation, an unhandled one does not), replay ordering, and the
	// cold-start brief's wake-reason tail (drvctl-053). Both omitempty, following the
	// Outcome/Rung/Commit forward-compatible precedent, so every event that is not a
	// `woken-by` hashes and serialises exactly as before.
	WokenChild string `yaml:"woken_child,omitempty"`
	WokenSeq   int    `yaml:"woken_seq,omitempty"`
	// To marks an event as a message addressed to the agent working the attempt
	// (drvctl-059): the board compose form sets it to "agent". It is the explicit
	// message marker the in-session unread notice counts — actor is never used, as
	// spine notes are stamped human:* too. omitempty, so every unmarked event hashes
	// and serialises exactly as before.
	To string `yaml:"to,omitempty"`
	// FailedRung and FailedTests carry a FAILING `test-result`'s diagnosis (drv-063):
	// the required rung the climb halted at and the tests/scenarios that failed in
	// it, so a refused review can name them. omitempty, following the Outcome/Rung/
	// Commit forward-compatible precedent, so every other event hashes and serialises
	// exactly as before.
	FailedRung  string   `yaml:"failed_rung,omitempty"`
	FailedTests []string `yaml:"failed_tests,omitempty"`
	// NewTicket names the ticket a `proposal-accept` created (drv-073, `draiver new
	// <ID> --from-proposal`): the human-supplied ID the accepted proposal became.
	// omitempty, following the Outcome/Rung/WokenChild precedent, so every other
	// event hashes and serialises exactly as before.
	NewTicket string `yaml:"new_ticket,omitempty"`
	Prev      string `yaml:"prev"`
	Hash      string `yaml:"hash"`

	Body string `yaml:"-"`
}

// hashable mirrors Event's frontmatter with the Hash field omitted (a field
// cannot hash itself) and TS pinned to a canonical RFC3339 UTC string, so the
// canonical form is byte-stable across marshals.
type hashable struct {
	Seq         int      `yaml:"seq"`
	Type        string   `yaml:"type"`
	TS          string   `yaml:"ts"`
	Actor       string   `yaml:"actor"`
	Ticket      string   `yaml:"ticket"`
	Attempt     string   `yaml:"attempt"`
	Refs        []int    `yaml:"refs,omitempty"`
	Artefacts   []string `yaml:"artefacts,omitempty"`
	Links       []Link   `yaml:"links,omitempty"`
	Outcome     string   `yaml:"outcome,omitempty"`
	Rung        string   `yaml:"rung,omitempty"`
	Commit      string   `yaml:"commit,omitempty"`
	Environment string   `yaml:"environment,omitempty"`
	Supersedes  []int    `yaml:"supersedes,omitempty"`
	Tags        []string `yaml:"tags,omitempty"`
	WokenChild  string   `yaml:"woken_child,omitempty"`
	WokenSeq    int      `yaml:"woken_seq,omitempty"`
	To          string   `yaml:"to,omitempty"`
	FailedRung  string   `yaml:"failed_rung,omitempty"`
	FailedTests []string `yaml:"failed_tests,omitempty"`
	NewTicket   string   `yaml:"new_ticket,omitempty"`
	Prev        string   `yaml:"prev"`
}

// ComputeHash returns the sha256 (hex) over the event's canonical frontmatter
// (excluding the hash field, which includes prev for chain linkage) followed by
// the body. Editing any field, the body, or prev changes the hash.
func (e Event) ComputeHash() string {
	h := hashable{
		Seq:         e.Seq,
		Type:        e.Type,
		TS:          e.TS.UTC().Format(time.RFC3339),
		Actor:       e.Actor,
		Ticket:      e.Ticket,
		Attempt:     e.Attempt,
		Refs:        e.Refs,
		Artefacts:   e.Artefacts,
		Links:       e.Links,
		Outcome:     e.Outcome,
		Rung:        e.Rung,
		Commit:      e.Commit,
		Environment: e.Environment,
		Supersedes:  e.Supersedes,
		Tags:        e.Tags,
		WokenChild:  e.WokenChild,
		WokenSeq:    e.WokenSeq,
		To:          e.To,
		FailedRung:  e.FailedRung,
		FailedTests: e.FailedTests,
		NewTicket:   e.NewTicket,
		Prev:        e.Prev,
	}
	front, err := yaml.Marshal(h)
	if err != nil {
		// yaml.Marshal on this fixed struct cannot fail in practice.
		panic("event: canonical marshal failed: " + err.Error())
	}
	// Canonicalize the body exactly as it is persisted (trailing newlines
	// trimmed) so a parsed event recomputes to the same hash.
	body := strings.TrimRight(e.Body, "\n")
	sum := sha256.Sum256(append(front, append([]byte("\n"), []byte(body)...)...))
	return hex.EncodeToString(sum[:])
}

// Marshal renders the event to its on-disk form: a YAML frontmatter block
// (including the hash) delimited by --- lines, followed by the markdown body.
func (e Event) Marshal() ([]byte, error) {
	// Normalize TS so the persisted frontmatter matches the hashed form.
	e.TS = e.TS.UTC().Truncate(time.Second)
	front, err := yaml.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("marshal frontmatter: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(front)
	buf.WriteString("---\n")
	body := strings.TrimRight(e.Body, "\n")
	if body != "" {
		buf.WriteString(body)
		buf.WriteString("\n")
	}
	return buf.Bytes(), nil
}

// Parse reads an event from its on-disk form.
func Parse(data []byte) (Event, error) {
	s := string(data)
	if !strings.HasPrefix(s, "---\n") {
		return Event{}, fmt.Errorf("event: missing frontmatter opener")
	}
	rest := s[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		// Allow a frontmatter-only file whose closing --- ends the input.
		if strings.HasSuffix(rest, "\n---") {
			end = len(rest) - len("\n---")
		} else {
			return Event{}, fmt.Errorf("event: missing frontmatter closer")
		}
	}
	front := rest[:end]
	var e Event
	if err := yaml.Unmarshal([]byte(front), &e); err != nil {
		return Event{}, fmt.Errorf("event: unmarshal frontmatter: %w", err)
	}
	bodyStart := end + len("\n---\n")
	if bodyStart <= len(rest) {
		e.Body = strings.TrimRight(rest[min(bodyStart, len(rest)):], "\n")
	}
	return e, nil
}

// Filename is the write-once log filename for the event: a filesystem-safe
// basic-ISO-8601 UTC timestamp, a zero-padded sequence, and the type. It sorts
// lexicographically into causal order.
func (e Event) Filename() string {
	return fmt.Sprintf("%s-%04d-%s.md", e.TS.UTC().Format("20060102T150405Z"), e.Seq, e.Type)
}
