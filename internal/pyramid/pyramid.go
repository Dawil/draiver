// Package pyramid loads a repo's test-pyramid declaration — the ordered ladder of
// verification levels a worktree ships in its .test-pyramid.yaml. It is the first
// rung of the test-pyramid epic (drv-009) and is deliberately data-model only: it
// parses, validates, and exposes structure. Execution, gating, logging, and UI are
// later tickets.
//
// The declaration is the generic, loosely-coupled verification twin of the
// `git remote` forge coupling: a repo says how it wants to be verified without the
// supervisor hardcoding any one toolchain. Resolution mirrors config.Load's
// missing-file-is-fine discipline — a repo that declares no pyramid is a valid
// state, not an error — but keeps "absent" distinguishable from "present" because
// having no declared pyramid is itself a meaningful, useful answer here.
package pyramid

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// FileName is the fixed basename resolved under a worktree path. It sits at the
// repo root, alongside the code it verifies.
const FileName = ".test-pyramid.yaml"

// Level is one rung of the pyramid: a named verification step and the shell
// command that runs it. A level says *what the code is* (its Run); *where it runs*
// is factored out into a named Environment (drv-012), which a level references by
// name via Environment — unset means the implicit ambient context (today's
// behaviour), so existing files keep working.
type Level struct {
	// Name is a unique, non-blank identifier for the rung (e.g. "unit").
	Name string `yaml:"name"`
	// Run is the shell command that executes the rung. Non-blank.
	Run string `yaml:"run"`
	// Environment optionally names one entry in the pyramid's Environments list —
	// the context this rung executes in (local / staging / QA …). Blank is the
	// implicit ambient context: no up/down/healthcheck, run as today. A non-blank
	// name that resolves to no environment is a validation error (see validate).
	Environment string `yaml:"environment"`
	// CucumberJSON optionally names the standard cucumber-JSON report file this
	// rung's Run writes, relative to the worktree root. Setting it marks the rung a
	// BDD/acceptance rung (drv-016): after Run, draiver reads and consumes the
	// cucumber-JSON there — the runner-agnostic interchange drv-017 (artefact
	// storage) and drv-018 (HTML) build on. Blank is a plain rung: no report capture.
	// draiver never hardcodes a runner; the Run invokes whatever BDD tool the repo
	// configures (godog, cucumber-js, …), and only the emitted JSON is consumed.
	// drv-017 captures this file as part of the rung's artefact set.
	CucumberJSON string `yaml:"cucumber_json"`
	// Artifacts are the optional additional output files/dirs this rung produces that
	// `draiver test --log` captures into the attempt's artefacts/ store under a
	// per-run key — alongside CucumberJSON: an embeddings/screenshots dir, and any
	// script-output files (drv-017). Paths are relative to the worktree. Empty → the
	// rung captures only its CucumberJSON (if any) and nothing else.
	Artifacts []string `yaml:"artifacts,omitempty"`
	// Required marks whether this rung GATES the review (drv-025), orthogonally to its
	// altitude (list position). It is a pointer so "unset" is distinguishable from an
	// explicit false: nil defaults to required (see IsRequired), so every rung in a
	// pre-drv-025 file keeps gating exactly as before. required:false makes the rung
	// *advisory* — still defined, still run when it lies in the climb path, and still
	// reported, but a red result (a genuine failure OR an unready environment) never
	// blocks the review gate and never halts the climb. A required rung may legitimately
	// sit *above* an advisory one; the required set need not be a contiguous prefix.
	Required *bool `yaml:"required,omitempty"`
}

// IsRequired reports whether this rung gates the review. A nil Required pointer —
// a level that omits the key, i.e. every level in a pre-drv-025 file — defaults to
// true, preserving the original "every rung gates" behaviour. required:false is the
// only way to make a rung advisory.
func (l Level) IsRequired() bool {
	return l.Required == nil || *l.Required
}

// Healthcheck is one readiness probe of an Environment: a named shell command that
// must exit zero before a rung's Run executes. It probes a dependency draiver does
// NOT own (a sibling's deployed infra, a staging URL) — so a red probe is a
// dependency-not-ready *block*, not a code fault (see the control-outcome mapping
// in cmd/test.go). An environment may carry zero or more.
type Healthcheck struct {
	// Name is a non-blank label for the probe (e.g. "postgres-up"), used in output.
	Name string `yaml:"name"`
	// Script is the non-blank shell command whose exit code is the probe verdict.
	Script string `yaml:"script"`
}

// Environment is a named, reusable context a rung executes in: how to bring it Up,
// tear it Down, and probe whether its dependencies are ready (Healthchecks). It
// draws the same own-it-vs-observe-it line the forge coupling does — Up/Down are an
// env draiver *owns* (its ExecStartPre/ExecStopPost), Healthchecks observe an env
// it does *not*. Up and Down are optional (a local env may need neither);
// Healthchecks may be empty.
type Environment struct {
	// Name is a unique, non-blank identifier a Level references via Environment.
	Name string `yaml:"name"`
	// Up optionally brings the environment up before a rung runs. Like a Level's Run,
	// it is a shell command *string* executed via `sh -c` (not a path draiver points
	// at); inline the command, or `sh -c` a script file yourself. A non-zero exit is
	// an infrastructure fault (the harness, not the agent's code) → escalate.
	Up string `yaml:"up"`
	// Down optionally tears the environment down after a rung. Like Up and a Level's
	// Run, it is a shell command string executed via `sh -c`. It runs unconditionally
	// (pass or fail) and best-effort: a failure never changes a rung's verdict.
	Down string `yaml:"down"`
	// Healthchecks are the readiness probes run after Up and before the rung's Run;
	// a red probe blocks the rung (dependency not ready), it is not a code fault.
	Healthchecks []Healthcheck `yaml:"healthchecks"`
	// URL optionally declares how to reach a running instance of this environment,
	// as a template the review-env launcher expands with the parameterisation vars it
	// injects — `${DRAIVER_REVIEW_PORT}` / `$DRAIVER_REVIEW_INSTANCE` (and `${VAR}`
	// for any Params default). It is the agent-authored surface for the review URL
	// (drv-020): draiver never guesses the host:port; the repo says how to form it,
	// and the launcher reveals the expanded link only once the healthchecks are green.
	// Blank for a plain test environment that exposes nothing to click (drv-012).
	URL string `yaml:"url"`
	// Params optionally declares the non-secret parameterisation env vars this
	// environment's scripts consume, with defaults — a repo-declared surface layered
	// UNDER draiver's injected DRAIVER_REVIEW_* vars (which always win), so `${VAR}`
	// in URL and the scripts' own `$VAR` reads resolve even when the operator sets
	// nothing. Secret injection stays out of scope (drv-012's deferred question).
	Params []Param `yaml:"params,omitempty"`
}

// Param is one repo-declared parameterisation variable an Environment's scripts
// expect: a name and an optional default. It is the non-secret declaration surface
// (drv-020) the launcher folds into the script environment beneath its own injected
// DRAIVER_REVIEW_* vars. A blank default is a declared-but-unset var (documented,
// resolves to empty) — still useful as the env-var contract the scripts read.
type Param struct {
	// Name is the non-blank env-var name (e.g. "DB_NAME").
	Name string `yaml:"name"`
	// Default is the value injected when the operator supplies none. May be blank.
	Default string `yaml:"default"`
}

// Promotion declares how draiver VERIFIES that a change has been promoted to an
// environment (drv-043) — never how it is promoted. It is a separate axis from the
// testing-V levels: a promotion references no Level and `draiver test` never runs
// one, exactly as a review environment is bound to no level. A promotion is keyed by
// its Environment (one promotion per environment), reusing that environment's
// up/down/healthchecks/url/params machinery; what makes a promotion succeed is the
// repo-authored QA command — exit 0 == promoted-and-healthy, the whole contract.
type Promotion struct {
	// Environment is the non-blank name of an entry in the pyramid's Environments
	// list — validated the same way a Level's Environment is. It is also the
	// promotion's identity: at most one promotion per environment.
	Environment string `yaml:"environment"`
	// Base is the branch this environment tracks (e.g. what is deployed to dev). In
	// v1 it is descriptive metadata only: recorded on the result, shown in the UI, and
	// exported to the qa/healthcheck scripts as $DRAIVER_PROMOTE_BASE so a repo *can*
	// use it. draiver itself never merges into or diffs against it (loose coupling).
	Base string `yaml:"base"`
	// QA is the non-blank shell command whose exit status defines promotion success —
	// to a promotion what a Level's Run is to a rung. exit 0 == promoted-and-healthy.
	QA string `yaml:"qa"`
}

// Pyramid is a repo's parsed, validated test-pyramid declaration. Levels is an
// ordered list, bottom-to-top: the list order IS the pyramid, so the last entry is
// the target (top) rung. Environments is an unordered, by-name set of the contexts
// levels can reference; it is a sibling of Levels, not nested under one, precisely
// so one staging/QA context defined once can be shared by several rungs. Promotions
// is a separate, non-gating axis (drv-043) — bound to environments by name, run by
// `draiver promote`, never by `draiver test`.
type Pyramid struct {
	Levels       []Level       `yaml:"levels"`
	Environments []Environment `yaml:"environments"`
	Promotions   []Promotion   `yaml:"promotions,omitempty"`
}

// Promotion resolves the promotion declared for an environment by name. ok is false
// for a blank name or one with no declared promotion. For a Pyramid returned by
// Load/Parse a promotion's Environment always resolves to a declared environment
// (validate guarantees it); this looks up the promotion itself, the by-name accessor
// the `draiver promote` verb and the UI promotion panel need.
func (p *Pyramid) Promotion(env string) (Promotion, bool) {
	want := strings.TrimSpace(env)
	if want == "" {
		return Promotion{}, false
	}
	for _, pr := range p.Promotions {
		if strings.TrimSpace(pr.Environment) == want {
			return pr, true
		}
	}
	return Promotion{}, false
}

// PromotionResult is one logged promotion outcome the UI folds over: the environment
// a `promotion-result` event names and the commit it verified. It is the promotion
// twin of Result — a neutral pair deliberately decoupled from internal/event, so this
// data-model package stays free of the log schema. The caller maps its passing
// promotion-result events onto PromotionResults (a failing result is informational
// only and is not a green, so callers pass only the passes they want folded).
type PromotionResult struct {
	Environment string
	Commit      string
}

// PromotedAtHEAD folds promotion results down to "which promotions are green at this
// commit": the set of declared-promotion environments that have a PromotionResult
// whose Commit equals head. It is the promotion twin of HighestAtHEAD — a result
// naming an environment with no declared promotion (a removed/renamed promotion) is
// ignored, and a result whose Commit != head is stale and does not count, so a commit
// made after the promotion correctly invalidates it. The returned set is keyed by
// environment name for O(1) lookup; an empty map means nothing is promoted at HEAD.
func (p *Pyramid) PromotedAtHEAD(results []PromotionResult, head string) map[string]bool {
	declared := make(map[string]bool, len(p.Promotions))
	for _, pr := range p.Promotions {
		declared[strings.TrimSpace(pr.Environment)] = true
	}
	green := map[string]bool{}
	for _, r := range results {
		if r.Commit != head {
			continue
		}
		if declared[r.Environment] {
			green[r.Environment] = true
		}
	}
	return green
}

// EnvironmentFor resolves the Environment a level targets. ok is false when the
// level binds no environment (the ambient context) — the common case. For a
// Pyramid returned by Load/Parse, a level whose Environment is non-blank always
// resolves (validate guarantees it), so ok is false there only for the unset case;
// a non-blank name that matches nothing still returns (nil, false) defensively, for
// callers holding a hand-built, unvalidated Pyramid.
func (p *Pyramid) EnvironmentFor(lv Level) (*Environment, bool) {
	want := strings.TrimSpace(lv.Environment)
	if want == "" {
		return nil, false
	}
	for i := range p.Environments {
		if strings.TrimSpace(p.Environments[i].Name) == want {
			return &p.Environments[i], true
		}
	}
	return nil, false
}

// EnvironmentByName resolves an environment by its name, independent of any level
// binding — the accessor the review-environment selector (drv-020's per-repo
// `reviewEnvironment`) needs, since it names an environment directly rather than via
// a rung's level. ok is false for a blank name or one that matches nothing; on a
// match it returns a pointer into the backing slice (like EnvironmentFor). It is the
// by-name twin of EnvironmentFor, which resolves the env a *level* targets.
func (p *Pyramid) EnvironmentByName(name string) (*Environment, bool) {
	want := strings.TrimSpace(name)
	if want == "" {
		return nil, false
	}
	for i := range p.Environments {
		if strings.TrimSpace(p.Environments[i].Name) == want {
			return &p.Environments[i], true
		}
	}
	return nil, false
}

// ReviewReady reports whether this environment is strong enough to back a review
// environment (drv-020): it must define Up *and* Down *and* at least one healthcheck.
// This is deliberately stricter than a generic drv-012 environment (where all three
// are optional) — the controlplane can only *guarantee and verify* teardown (down →
// confirm-down healthcheck → leak detection) when all three are present. It returns a
// descriptive error naming what is missing, so a misconfigured `reviewEnvironment`
// fails loudly at selection time rather than yielding a half-managed env. A nil
// receiver (no such environment) is reported as not-ready.
func (e *Environment) ReviewReady() error {
	if e == nil {
		return errors.New("no such environment")
	}
	var missing []string
	if strings.TrimSpace(e.Up) == "" {
		missing = append(missing, "up")
	}
	if strings.TrimSpace(e.Down) == "" {
		missing = append(missing, "down")
	}
	if len(e.Healthchecks) == 0 {
		missing = append(missing, "at least one healthcheck")
	}
	if len(missing) > 0 {
		return fmt.Errorf("environment %q is not review-ready: missing %s", e.Name, strings.Join(missing, ", "))
	}
	return nil
}

// Target returns the top (last) rung — the target the pyramid climbs toward. It is
// safe to call on any Pyramid returned by Load, since Load validates that Levels is
// non-empty.
func (p *Pyramid) Target() Level {
	return p.Levels[len(p.Levels)-1]
}

// HighestRequired returns the highest required rung in climb order — the default
// climb target for bare `draiver test` (what the review gate ultimately needs,
// decision drv-025) and the ceiling the per-repo TestRung narrows *down*. It is safe
// on any Pyramid returned by Load/Parse, which validates that at least one required
// rung exists (a zero-required pyramid is a config error). Advisory rungs above the
// highest required one are reached only by an explicit RUNG argument.
func (p *Pyramid) HighestRequired() Level {
	var hi Level
	for _, lv := range p.Levels {
		if lv.IsRequired() {
			hi = lv
		}
	}
	return hi
}

// Result is one logged rung outcome the review gate folds over: a rung that was
// recorded green (drvctl-048 only logs passing results) and the commit it passed
// at. It is a neutral pair deliberately decoupled from internal/event, so this
// data-model package stays free of the log schema — the caller maps its
// test-result events onto Results.
type Result struct {
	Rung   string
	Commit string
}

// HighestAtHEAD folds results down to "the highest logged rung at this commit":
// the top-most rung in climb order that has a Result whose Commit equals head. A
// Result naming a rung not in this pyramid (a renamed or removed level) is
// ignored, and a Result whose Commit != head is stale — it does not count, so a
// commit made after logging correctly invalidates it. ok is false when no result
// matches HEAD at all, i.e. nothing was climbed at this commit.
//
// The fold is trivial precisely because only green results are logged: there is
// no failing/partial state to reconcile, just the highest rung present at HEAD.
//
// Since drv-025 split altitude from enforcement, this is the DISPLAY fold — it
// drives the read-only pyramid badge (internal/web), which shows how high the climb
// reached regardless of which rungs gate. The *review gate* no longer uses it: it
// folds the required set via RequiredStatus below.
func (p *Pyramid) HighestAtHEAD(results []Result, head string) (Level, bool) {
	index := make(map[string]int, len(p.Levels))
	for i, lv := range p.Levels {
		index[lv.Name] = i
	}
	best := -1
	for _, r := range results {
		if r.Commit != head {
			continue
		}
		if i, ok := index[r.Rung]; ok && i > best {
			best = i
		}
	}
	if best < 0 {
		return Level{}, false
	}
	return p.Levels[best], true
}

// RequiredStatus folds the logged Results and HEAD into the review-gate verdict
// (drv-025): the required rungs that are satisfied (provably green at HEAD) and the
// required rungs still outstanding, both in climb order. The gate admits iff
// outstanding is empty; the refusal names outstanding.
//
// A required rung is satisfied when some result at HEAD names a rung at or above it
// in climb order. This is sound because `draiver test` halts at the first non-green
// *required* rung, so reaching (and logging) the rung at climb-index j proves every
// required rung at index ≤ j passed — advisory reds between them never break the
// chain, since they do not halt the climb. A Result whose Commit != head is stale
// and does not count (a later commit invalidates it), exactly as before; a Result
// naming a rung absent from this pyramid is ignored.
//
// It supersedes the single-top-rung admission test: the gate is the fold over the
// whole required SET, which need not be a contiguous prefix — a required rung may
// sit above an advisory one and is still required to be green.
func (p *Pyramid) RequiredStatus(results []Result, head string) (satisfied, outstanding []Level) {
	index := make(map[string]int, len(p.Levels))
	for i, lv := range p.Levels {
		index[lv.Name] = i
	}
	maxIdx := -1
	for _, r := range results {
		if r.Commit != head {
			continue
		}
		if i, ok := index[r.Rung]; ok && i > maxIdx {
			maxIdx = i
		}
	}
	for i, lv := range p.Levels {
		if !lv.IsRequired() {
			continue
		}
		if i <= maxIdx {
			satisfied = append(satisfied, lv)
		} else {
			outstanding = append(outstanding, lv)
		}
	}
	return satisfied, outstanding
}

// Load resolves and reads .test-pyramid.yaml from a worktree path.
//
// A missing file is a valid, non-error state: it returns (nil, nil), meaning "this
// repo declares no pyramid", mirroring config.Load's missing-file-is-fine
// discipline. A present file is parsed and validated; a malformed or invalid file
// IS an error, so a typo is surfaced rather than silently ignored (unlike a missing
// one).
//
// Unknown mapping keys are ignored (yaml.v3's default decode), which keeps the
// parser forward-compatible: a newer file carrying a not-yet-known key (a future
// up/down/healthcheck/timeout) still loads under an older binary without a schema
// break.
func Load(worktreePath string) (*Pyramid, error) {
	path := filepath.Join(worktreePath, FileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read pyramid %s: %w", path, err)
	}
	p, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// Parse decodes and validates a pyramid from raw .test-pyramid.yaml bytes — the
// content-addressed core of Load, for callers that hold the file's bytes rather
// than a directory on disk (e.g. a read-only board reading it from a branch ref
// via `git show <branch>:.test-pyramid.yaml`, with no live worktree to Load from).
// Unlike Load, an empty/absent file is the caller's concern: Parse validates that
// there is at least one level.
func Parse(data []byte) (*Pyramid, error) {
	var p Pyramid
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse pyramid: %w", err)
	}
	if err := p.validate(); err != nil {
		return nil, fmt.Errorf("invalid pyramid: %w", err)
	}
	return &p, nil
}

// Semantics decodes pyramid YAML into a generic tree — every key, not only those
// Pyramid models — and re-encodes it as indented JSON: the file's meaning with its
// comments and formatting stripped. drv-061 pins this repo's own pyramid to a golden of
// it, so its prose can move to docs while the config provably stays the same.
func Semantics(data []byte) ([]byte, error) {
	var tree any
	if err := yaml.Unmarshal(data, &tree); err != nil {
		return nil, fmt.Errorf("parse pyramid: %w", err)
	}
	out, err := json.MarshalIndent(tree, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// validate enforces the invariants: at least one level, every level name unique and
// non-blank, every run non-blank; every environment name unique and non-blank, each
// healthcheck's name and script non-blank; and every level's environment (when set)
// resolves to a declared environment. Blank means empty-after-trim, so a field of
// only whitespace is rejected as the typo it almost certainly is.
func (p *Pyramid) validate() error {
	if len(p.Levels) == 0 {
		return errors.New("levels is empty: a pyramid needs at least one level")
	}

	// Environments first, so a level's environment can be resolved against a known
	// name set below.
	envs := make(map[string]bool, len(p.Environments))
	for i, env := range p.Environments {
		name := strings.TrimSpace(env.Name)
		if name == "" {
			return fmt.Errorf("environment %d: name is blank", i)
		}
		if envs[name] {
			return fmt.Errorf("environment %d: duplicate name %q", i, name)
		}
		envs[name] = true
		for j, hc := range env.Healthchecks {
			if strings.TrimSpace(hc.Name) == "" {
				return fmt.Errorf("environment %q healthcheck %d: name is blank", name, j)
			}
			if strings.TrimSpace(hc.Script) == "" {
				return fmt.Errorf("environment %q healthcheck %q: script is blank", name, strings.TrimSpace(hc.Name))
			}
		}
	}

	seen := make(map[string]bool, len(p.Levels))
	for i, lv := range p.Levels {
		name := strings.TrimSpace(lv.Name)
		if name == "" {
			return fmt.Errorf("level %d: name is blank", i)
		}
		if seen[name] {
			return fmt.Errorf("level %d: duplicate name %q", i, name)
		}
		seen[name] = true
		if strings.TrimSpace(lv.Run) == "" {
			return fmt.Errorf("level %d (%q): run is blank", i, name)
		}
		if env := strings.TrimSpace(lv.Environment); env != "" && !envs[env] {
			return fmt.Errorf("level %q: environment %q is not declared (environments: %s)", name, env, envNames(p))
		}
	}

	// At least one rung must gate the review (drv-025). `required` is orthogonal to
	// order — there is no contiguity constraint — but a pyramid with *zero* required
	// rungs has nothing for the review gate to enforce, which is a config error, not
	// an intentionally ungated repo (a repo with no pyramid file at all stays ungated,
	// as today). Reject it so the mistake surfaces at load rather than silently
	// admitting every claim.
	required := 0
	for _, lv := range p.Levels {
		if lv.IsRequired() {
			required++
		}
	}
	if required == 0 {
		return errors.New("no required levels: at least one level must be required (omit `required` or set required: true) so the review gate has something to enforce")
	}

	// Promotions (drv-043) are a separate axis: each needs a non-blank environment
	// resolving to a declared environment and a non-blank qa command, and no two may
	// name the same environment (a promotion is keyed by its environment). An
	// absent/empty promotions: section is a no-op, so older files stay valid.
	promoted := make(map[string]bool, len(p.Promotions))
	for i, pr := range p.Promotions {
		env := strings.TrimSpace(pr.Environment)
		if env == "" {
			return fmt.Errorf("promotion %d: environment is blank", i)
		}
		if !envs[env] {
			return fmt.Errorf("promotion %d: environment %q is not declared (environments: %s)", i, env, envNames(p))
		}
		if promoted[env] {
			return fmt.Errorf("promotion %d: duplicate environment %q (at most one promotion per environment)", i, env)
		}
		promoted[env] = true
		if strings.TrimSpace(pr.QA) == "" {
			return fmt.Errorf("promotion %q: qa is blank", env)
		}
	}
	return nil
}

// envNames lists the declared environment names, for an error that names what the
// level could have referenced. It returns "none" when no environments are declared.
func envNames(p *Pyramid) string {
	if len(p.Environments) == 0 {
		return "none"
	}
	names := make([]string, len(p.Environments))
	for i, env := range p.Environments {
		names[i] = env.Name
	}
	return strings.Join(names, ", ")
}

// TicketEnvVar names the ticket id draiver exports to every rung command (run, up,
// down, healthcheck) and promotion qa it executes for an attempt (drv-052). Rungs
// already inherit $DRAIVER_ATTEMPT from the agent's own environment, but nothing told
// them *which ticket* they verify; a repo-level check keyed on the ticket (e.g. "this
// ticket has a changelog fragment") needs it. draiver attaches no meaning to it.
const TicketEnvVar = "DRAIVER_TICKET"

// SelectEnvVar carries `draiver test RUNG --select S` to the rung's run: (drv-074): an
// opaque, advisory selector draiver passes through verbatim and never interprets. The
// rung decides what S means (draiver's own evals rung maps it to promptfoo's
// --filter-pattern) and may ignore it. Empty or unset means "no selector".
const SelectEnvVar = "DRAIVER_SELECT"

// TicketEnv returns the environment additions that carry ticket to a rung command,
// layered over any other extra env (the overlay contract). A blank ticket — a run
// outside an attempt branch — adds nothing, leaving the command to decide what an
// unknown ticket means.
func TicketEnv(extra []string, ticket string) []string {
	if strings.TrimSpace(ticket) == "" {
		return extra
	}
	return append(append([]string(nil), extra...), TicketEnvVar+"="+ticket)
}
