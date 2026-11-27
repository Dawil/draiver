// Package store resolves the on-disk layout of the ticket data root. A ticket
// holds a shared spec.md plus one or more attempts; each attempt owns its own
// log, artefacts, hash chain, and generated state.md. store owns paths only;
// reading and appending the log lives in ticketlog.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Root is a resolved data-root directory holding one folder per ticket.
type Root struct{ Dir string }

// Resolve picks the data root from, in order: an explicit flag value, the
// DRAIVER_DATA environment variable, then ~/.draiver/data.
func Resolve(flagVal string) (Root, error) {
	dir := flagVal
	if dir == "" {
		dir = os.Getenv("DRAIVER_DATA")
	}
	if dir == "" {
		def, err := DefaultDir()
		if err != nil {
			return Root{}, err
		}
		dir = def
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Root{}, fmt.Errorf("resolve data root: %w", err)
	}
	return Root{Dir: abs}, nil
}

// DefaultDir is the data root Resolve falls back to with no --data flag and no
// $DRAIVER_DATA: ~/.draiver/data. The board compares against it to decide whether
// a CLI command it hands the operator must carry an explicit --data (drvweb-029).
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve data root: %w", err)
	}
	return filepath.Join(home, ".draiver", "data"), nil
}

// --- root-level runtime paths (draiverctld; rebuildable, out of the hash chain) ---

// ControllerPath is the running controller's identity record: the pid and boot
// nonce of the `ctl up` supervisor ("pid 1"), written on start and removed on
// clean exit. It is the root-level "is the daemon up?" handle the imperative
// client verbs probe before handing an attempt off, and the nonce that stamps
// their transient desired-markers so a marker dies with the daemon that owns it
// (drvctl-016). It is deliberately outside any ticket, since one controller
// spans all of them.
func (r Root) ControllerPath() string { return filepath.Join(r.Dir, "controller.json") }

// RecallMetricsPath is the root-level, append-only observability sink `recall`
// writes one line to per invocation (drv-036): which ticket/attempt was read, the
// read mode, and the seqs it surfaced. It is deliberately root-level (one sink across
// all tickets, so per-ticket and per-fact counts fold from a single file) and out of
// any attempt's hash chain — it is a read-side side-channel, never truth, rebuildable
// and safe to delete. `recall` writes it best-effort; `recall-stats` folds it.
func (r Root) RecallMetricsPath() string { return filepath.Join(r.Dir, "recall-metrics.jsonl") }

// CodebasesPath is the codebase registry (drv-069): every codebase's stored ID and
// local repo path. A file, not a directory, because ListTickets reads every
// subdirectory of the root as a ticket. Unlike the runtime files above it is
// durable: it holds the only copy of an ID that was set by `codebase rename`.
func (r Root) CodebasesPath() string { return filepath.Join(r.Dir, "codebases.json") }

// --- ticket-level paths (shared across attempts) ---

// TicketDir is the folder for a ticket id.
func (r Root) TicketDir(id string) string { return filepath.Join(r.Dir, id) }

// SpecPath is the immutable design input for a ticket, shared across attempts.
func (r Root) SpecPath(id string) string { return filepath.Join(r.TicketDir(id), "spec.md") }

// AttemptsDir holds a ticket's attempts.
func (r Root) AttemptsDir(id string) string { return filepath.Join(r.TicketDir(id), "attempts") }

// --- attempt-level paths ---

// AttemptDir is the folder for one attempt on a ticket.
func (r Root) AttemptDir(id, attempt string) string {
	return filepath.Join(r.AttemptsDir(id), attempt)
}

// AttemptMetaPath is an attempt's provenance file (tool, model, started, ...).
func (r Root) AttemptMetaPath(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "attempt.md")
}

// LogDir is the append-only event directory for one attempt.
func (r Root) LogDir(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "log")
}

// ArtefactsDir holds blobs an attempt's log references.
func (r Root) ArtefactsDir(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "artefacts")
}

// StatePath is the generated projection for one attempt (never read as truth).
func (r Root) StatePath(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "state.md")
}

// ReviewEnvPath is one review-environment lifecycle record for an attempt (drv-020,
// drv-034): the persistent, out-of-band state the controlplane tracks for a launched
// review env between requests — down / starting / up+url / teardown-failed, plus the
// allocated port, instance slug, reviewed commit, and review worktree path. Like
// DesiredMarkerPath it is rebuildable runtime state, not part of the hash chain, and
// lives at the attempt root (alongside state.md) so it survives a session flush that
// clears the session/ dir but is reclaimed when the whole attempt is.
//
// drv-034 keys the record by (attempt, environment) so one attempt can run several
// review envs concurrently — each environment the pyramid declares gets its own file,
// named reviewenv-<sanitized>-<hash6>.json. The hash of the RAW environment name
// guarantees uniqueness even when two names sanitise to the same slug (env names are
// only validated unique+non-blank, so arbitrary characters are possible); the slug
// keeps the filename legible. A missing file means "this env has never been launched
// for this attempt" (the Down state).
func (r Root) ReviewEnvPath(id, attempt, env string) string {
	return filepath.Join(r.AttemptDir(id, attempt), reviewEnvFile(env))
}

// ReviewEnvLegacyPath is the pre-drv-034 single-record path (reviewenv.json), kept so
// the per-env Load can dual-read: a per-env file first, then this legacy file iff its
// recorded Environment matches the name being loaded. A first post-upgrade write lands
// in the per-env path and shadows this, so the legacy file is read-only migration tail.
func (r Root) ReviewEnvLegacyPath(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "reviewenv.json")
}

// reviewEnvFile builds the per-env record filename. The 6-hex SHA-256 prefix of the
// raw env name is the uniqueness guarantee; the sanitised slug is cosmetic legibility.
func reviewEnvFile(env string) string {
	sum := sha256.Sum256([]byte(env))
	h := hex.EncodeToString(sum[:])[:6]
	return "reviewenv-" + sanitizeEnvSlug(env) + "-" + h + ".json"
}

// sanitizeEnvSlug lowercases an env name and collapses every run of non-[a-z0-9] to a
// single '-', trimmed and length-capped — a filesystem-safe, legible stem. It is NOT a
// uniqueness key (two names can collapse to the same slug); reviewEnvFile pairs it with
// a hash of the raw name for that.
func sanitizeEnvSlug(env string) string {
	raw := strings.ToLower(strings.TrimSpace(env))
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		s = "env"
	}
	return s
}

// AttemptMetricsPath is an attempt's derived agent-performance metrics record
// (drv-054): the persisted output of `draiver metrics --compute`, folded from the
// session transcript, the log and the final diff. It is derived data, outside the
// hash chain and outside the rebuildable session/ dir (so a session flush does not
// drop it). It is safe to delete and is rebuilt from the transcript on the next
// compute. It is deliberately separate from attempt.md's `metrics:` token block.
func (r Root) AttemptMetricsPath(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "metrics.json")
}

// DesiredMarkerPath is an attempt's transient imperative desired-marker: the
// stamped "the client asked the daemon to run this now" flag `ctl start` writes
// and the reconcile loop unions into its desired set (drvctl-016). It is
// rebuildable runtime state, not part of the hash chain, and lives at the
// attempt root (alongside the generated state.md) so it survives a session
// flush that clears the session/ dir.
func (r Root) DesiredMarkerPath(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "desired.json")
}

// StopRequestPath is the `ctl stop` handoff request a client writes for the running
// `ctl up` to serve (drvctl-061): the daemon owns the live session, so it — not the
// client — runs the checkpoint-before-reap. Transient, nonce-stamped like the
// desired marker, and out of the hash chain.
func (r Root) StopRequestPath(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "stop-request.json")
}

// StopResultPath is where the daemon reports how it served a `ctl stop` request
// (drvctl-061), for the waiting client to read.
func (r Root) StopResultPath(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "stop-result.json")
}

// --- session runtime paths (draiverctld; rebuildable, out of the hash chain) ---

// SessionDir holds an attempt's per-session runtime state. It is rebuildable
// from disk plus the live process table and is deliberately excluded from the
// hash-chained log, so it is created on demand when a session starts rather than
// with the attempt.
func (r Root) SessionDir(id, attempt string) string {
	return filepath.Join(r.AttemptDir(id, attempt), "session")
}

// SessionMetaPath is the session's identity record (adapter, model, session id,
// pid, worktree, started).
func (r Root) SessionMetaPath(id, attempt string) string {
	return filepath.Join(r.SessionDir(id, attempt), "session.json")
}

// SessionStreamPath is the raw stream-json tee (the session "journal"); semantic
// events are promoted from it into the durable log.
func (r Root) SessionStreamPath(id, attempt string) string {
	return filepath.Join(r.SessionDir(id, attempt), "stream.jsonl")
}

// SessionMeterPath is the live token/cost/context + watchdog tally, folded into
// attempt.md metrics on retire.
func (r Root) SessionMeterPath(id, attempt string) string {
	return filepath.Join(r.SessionDir(id, attempt), "meter.json")
}

// SessionCtlLogPath is the attempt's per-attempt operational health log: the
// append-only JSON-lines record of draiverctld's own error-start/error-end
// transitions for this attempt (a wedged worktree, a lost model, ...), as opposed
// to stream.jsonl's agent stream. It is rebuildable runtime state — safe to
// delete; the daemon rebuilds its in-memory health view and re-emits on the next
// tick — and `ctl logs` surfaces it alongside the agent stream (drvctl-027).
func (r Root) SessionCtlLogPath(id, attempt string) string {
	return filepath.Join(r.SessionDir(id, attempt), "ctl.jsonl")
}

// SessionSystemLogPath is the attempt's per-attempt system-event journal (drv-045):
// the append-only JSON-lines record of operator-initiated system actions (provenance
// edits, git controls, review-env up/down, promotion checks) and draiverctld's
// per-attempt lifecycle (session start, retire/park), each stamped with its own
// recorded time at emit. It is the operational source the web "System Logs" panel
// tails, sitting beside ctl.jsonl (health) in the same session dir. Like ctl.jsonl it
// is rebuildable runtime state — safe to delete; the stream simply refills from
// subsequent actions — and out of the hash chain.
func (r Root) SessionSystemLogPath(id, attempt string) string {
	return filepath.Join(r.SessionDir(id, attempt), "system.jsonl")
}

// --- existence & listing ---

// Exists reports whether a ticket folder is present.
func (r Root) Exists(id string) bool {
	fi, err := os.Stat(r.TicketDir(id))
	return err == nil && fi.IsDir()
}

// AttemptExists reports whether an attempt folder is present.
func (r Root) AttemptExists(id, attempt string) bool {
	fi, err := os.Stat(r.AttemptDir(id, attempt))
	return err == nil && fi.IsDir()
}

// EnsureTicketDir creates the ticket folder (for the shared spec.md).
func (r Root) EnsureTicketDir(id string) error {
	if err := os.MkdirAll(r.TicketDir(id), 0o755); err != nil {
		return fmt.Errorf("ensure ticket dir %s: %w", id, err)
	}
	return nil
}

// EnsureAttemptDirs creates an attempt's log/ and artefacts/ subdirs (and every
// parent, including the ticket folder).
func (r Root) EnsureAttemptDirs(id, attempt string) error {
	for _, d := range []string{r.LogDir(id, attempt), r.ArtefactsDir(id, attempt)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("ensure %s: %w", d, err)
		}
	}
	return nil
}

// EnsureSessionDir creates an attempt's session/ runtime dir (and every parent).
func (r Root) EnsureSessionDir(id, attempt string) error {
	if err := os.MkdirAll(r.SessionDir(id, attempt), 0o755); err != nil {
		return fmt.Errorf("ensure session dir %s/%s: %w", id, attempt, err)
	}
	return nil
}

// ListTickets returns the ticket ids present under the root, sorted. A missing
// root is treated as empty, not an error.
func (r Root) ListTickets() ([]string, error) {
	return listDirs(r.Dir)
}

// ListAttempts returns the attempt ids for a ticket, sorted. A ticket with no
// attempts dir is treated as empty, not an error.
func (r Root) ListAttempts(id string) ([]string, error) {
	return listDirs(r.AttemptsDir(id))
}

func listDirs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}
