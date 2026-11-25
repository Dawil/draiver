package acceptance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Dawil/draiver/internal/metrics"
	"github.com/Dawil/draiver/internal/reconcile"
	"github.com/Dawil/draiver/internal/store"
)

// steps_metrics_drv067.go realises drv-067's acceptance criteria
// (features/metrics/metrics_drv067.feature): context tokens attributed to tool-call
// classes per attempt, a `draiver` context class, the unattributed bucket, and the
// per-class share aggregate with --split-at. It reuses drv-054's runner (m54Run) and
// drv-057's split parsing over its own world, stored under the same world key.

func init() {
	steps := map[string]StepFunc{
		"a drv-067 metrics world with mixed tool-call classes on widget-e":                  m67GivenWorld,
		"drv-920's context tokens and result chars are reported per class":                  m67ThenByClass,
		"drv-920's classes plus unattributed equal its context growth of 23500 tokens":      m67ThenSums,
		"drv-920's read context tokens equal the sum of its files' context_tokens":          m67ThenReadMatchesFiles,
		"I note the read context tokens summed over the drv-067 rows":                       m67NoteReadSum,
		"the --by file context_tokens sum to the noted read context tokens":                 m67ThenByFileSum,
		"drv-920 attributes its draiver brief and draiver test output to the draiver class": m67ThenDraiverClass,
		"drv-920 still counts draiver test as a test run":                                   m67ThenTestMetrics,
		"the aggregate carries the per-class share median, p90 and total for widget-e":      m67ThenAggregate,
		"the draiver share falls from the before cohort to the after cohort":                m67ThenCohortShares,
		"the attempt view lists context by class with draiver and unattributed": m54ThenOutputHas(
			"context by class", "context_growth_tokens", "draiver", "5000 tokens (21.3%)", "unattributed", "10500 tokens (44.7%)"),
		"the output shows a context share table with the draiver and unattributed classes": m54ThenOutputHas(
			"context share by class", "MEDIAN_SHARE", "P90_SHARE", "SHARE_OF_TOTAL", "draiver", "unattributed"),
		"the output shows a context share table per cohort": m57ThenOutputCount(
			map[string]int{"context share by class": 2, "== before": 1, "== after": 1}),
	}
	for _, args := range []string{
		"metrics drv-920 --compute --json",
		"metrics --codebase widget-e --compute --json",
		"metrics --codebase widget-e --stored --by file --json",
		"metrics drv-920 --stored",
		"metrics --codebase widget-e --stored",
		"metrics --codebase widget-e --compute --split-at context-change --json",
		"metrics --codebase widget-e --stored --split-at context-change",
	} {
		steps[`I run draiver "`+args+`"`] = m54Run(args)
	}
	for text, fn := range steps {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

// m67Transcript builds drv-067's claude-code stream for a worktree at cwd. Each
// request carries its prompt size in usage; the results between two requests share
// the growth. brief is the size of the `draiver brief` result.
func m67Transcript(cwd string, brief int) string {
	t0 := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	const sess, model = "fixture-session-drv067", "claude-fixture-1"
	var lines []any
	at := func(i int) string { return t0.Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05.000Z") }
	lines = append(lines, map[string]any{"type": "system", "subtype": "init", "cwd": cwd, "session_id": sess, "model": model, "timestamp": at(0)})
	type call struct {
		name   string
		input  map[string]any
		result int
	}
	// request i issues calls (one content-block line each, same message id and usage),
	// then their results follow.
	request := func(i, ctx int, calls ...call) {
		msg := fmt.Sprintf("msg_drv067_%02d", i)
		usage := map[string]any{"input_tokens": ctx, "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0, "output_tokens": 50}
		if len(calls) == 0 {
			lines = append(lines, map[string]any{"type": "assistant", "parent_tool_use_id": nil, "session_id": sess, "timestamp": at(i), "message": map[string]any{
				"model": model, "id": msg, "type": "message", "role": "assistant",
				"content": []any{map[string]any{"type": "text", "text": "done"}}, "usage": usage,
			}})
			return
		}
		for j, c := range calls {
			lines = append(lines, map[string]any{"type": "assistant", "parent_tool_use_id": nil, "session_id": sess, "timestamp": at(i), "message": map[string]any{
				"model": model, "id": msg, "type": "message", "role": "assistant",
				"content": []any{map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_drv067_%02d_%d", i, j), "name": c.name, "input": c.input}},
				"usage":   usage,
			}})
		}
		for j, c := range calls {
			lines = append(lines, map[string]any{"type": "user", "parent_tool_use_id": nil, "session_id": sess, "timestamp": at(i), "message": map[string]any{
				"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": fmt.Sprintf("toolu_drv067_%02d_%d", i, j),
					"content": strings.Repeat("x", c.result), "is_error": false}},
			}})
		}
	}
	bash := func(cmd string, n int) call { return call{"Bash", map[string]any{"command": cmd}, n} }
	read := func(p string, n int) call { return call{"Read", map[string]any{"file_path": filepath.Join(cwd, p)}, n} }
	ctx := 10000
	request(1, ctx, bash("draiver brief drv-920", brief))
	ctx += brief
	request(2, ctx, read("AGENTS.md", 1000), read("src/widget.go", 3000), call{"Grep", map[string]any{"pattern": "widget"}, 1000})
	ctx += 5000
	request(3, ctx, bash("go test ./...", 2000))
	ctx += 2000
	request(4, ctx, call{"Edit", map[string]any{"file_path": filepath.Join(cwd, "src/widget.go"), "old_string": "1", "new_string": "2"}, 1000})
	ctx += 1000
	request(5, ctx, bash("draiver test --log", 1000))
	ctx += 1000
	request(6, ctx)
	request(7, ctx+500) // a delta with no tool result in between

	var b strings.Builder
	for _, l := range lines {
		j, _ := json.Marshal(l)
		b.Write(j)
		b.WriteByte('\n')
	}
	return b.String()
}

// m67Attempt cuts ticket from repo's main (recording provenance), folds the transcript
// in, and commits the shipped src/widget.go on the attempt branch.
func m67Attempt(m *m54World, ticket, repo string, brief int) error {
	wt := filepath.Join(m.dir, "wt-"+ticket)
	id, err := m54Attempt(m.root, ticket, repo, m67Transcript(wt, brief), "review:widget fixed")
	if err != nil {
		return err
	}
	if err := gitc(repo, "worktree", "add", "-q", "-b", metrics.AttemptBranch(ticket, id), wt, "main"); err != nil {
		return err
	}
	if err := reconcile.RecordCut(m.root, ticket, id, wt, "0.0.0-acceptance"); err != nil {
		return err
	}
	if err := m54v2WriteFiles(wt, map[string]string{"src/widget.go": "package widget\n\nconst n = 2\n"}); err != nil {
		return err
	}
	return gitc(wt, "commit", "-qam", ticket+" ships src/widget.go")
}

func m67GivenWorld(w *World, sr *StepRun) error {
	dir, err := os.MkdirTemp("", "drv067-")
	if err != nil {
		return err
	}
	w.defer_(func() { os.RemoveAll(dir) })
	dir, _ = filepath.EvalSymlinks(dir)
	m := &m54World{dir: dir, data: filepath.Join(dir, "data")}
	m.root = store.Root{Dir: m.data}

	repo := filepath.Join(dir, "widget-e")
	if err := gitc(dir, "init", "-q", "-b", "main", repo); err != nil {
		return err
	}
	if err := m54v2WriteFiles(repo, map[string]string{
		"AGENTS.md":     "# Agents\nRun `go test ./...`.\n",
		"src/widget.go": "package widget\n\nconst n = 1\n",
	}); err != nil {
		return err
	}
	if err := gitc(repo, "add", "-A"); err != nil {
		return err
	}
	if err := gitc(repo, "commit", "-qm", "C0 widget-e"); err != nil {
		return err
	}
	if err := m67Attempt(m, "drv-920", repo, 4000); err != nil {
		return fmt.Errorf("drv-920: %w", err)
	}
	if err := m54v2WriteFiles(repo, map[string]string{"AGENTS.md": "# Agents\nRun `go test ./...`.\nThe brief is short now.\n"}); err != nil {
		return err
	}
	if err := gitc(repo, "commit", "-qam", "C1 a shorter brief"); err != nil {
		return err
	}
	if err := gitc(repo, "tag", "context-change"); err != nil {
		return err
	}
	for _, t := range []string{"drv-921", "drv-922"} {
		if err := m67Attempt(m, t, repo, 1000); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
	}
	w.set("drv054", m)
	attachText(sr, "metrics-drv067-world", fmt.Sprintf("widget-e %s\ndrv-920 cut before context-change, 4000-char brief\ndrv-921, drv-922 cut after, 1000-char brief\n\ndrv-920 transcript:\n%s",
		repo, m67Transcript(filepath.Join(dir, "wt-drv-920"), 4000)))
	return nil
}

func m67ThenByClass(w *World, sr *StepRun) error {
	r, err := m57Row(w)
	if err != nil {
		return err
	}
	v := r.Metrics
	return m54Check(sr, "context-by-class", map[string]any{
		"context_tokens_by_class": v.ContextTokensByClass, "result_chars_by_class": v.ResultCharsByClass,
	}, map[string]any{
		"context_tokens_by_class": map[string]int{"draiver": 5000, "read": 4000, "search": 1000, "test": 2000, "edit": 1000},
		"result_chars_by_class":   map[string]int{"draiver": 5000, "read": 4000, "search": 1000, "test": 2000, "edit": 1000},
	})
}

func m67ThenSums(w *World, sr *StepRun) error {
	r, err := m57Row(w)
	if err != nil {
		return err
	}
	v := r.Metrics
	sum := v.ContextTokensUnattributed
	for _, n := range v.ContextTokensByClass {
		sum += n
	}
	return m54Check(sr, "context-growth", map[string]any{
		"context_growth_tokens": v.ContextGrowthTokens, "context_tokens_unattributed": v.ContextTokensUnattributed,
		"classes + unattributed": sum,
	}, map[string]any{
		"context_growth_tokens": 23500, "context_tokens_unattributed": 10500, "classes + unattributed": 23500,
	})
}

func m67ThenReadMatchesFiles(w *World, sr *StepRun) error {
	r, err := m57Row(w)
	if err != nil {
		return err
	}
	files, sum := map[string]int{}, 0
	for _, f := range r.Metrics.Files {
		files[f.Path] = f.ContextTokens
		sum += f.ContextTokens
	}
	return m54Check(sr, "read-vs-files", map[string]any{
		"read": r.Metrics.ContextTokensByClass["read"], "Σ files context_tokens": sum, "files": files,
		"read_context_tokens_unfiled": r.Metrics.ReadContextTokensUnfiled,
	}, map[string]any{
		"read": 4000, "Σ files context_tokens": 4000, "files": map[string]int{"AGENTS.md": 1000, "src/widget.go": 3000},
		"read_context_tokens_unfiled": 0,
	})
}

type m67Note struct{ readSum int }

func m67NoteReadSum(w *World, sr *StepRun) error {
	m, err := m54Get(w)
	if err != nil {
		return err
	}
	rep, err := m54Codebase(m)
	if err != nil {
		return err
	}
	n := &m67Note{}
	var parts []string
	for _, r := range rep.Rows {
		if r.Metrics == nil {
			return fmt.Errorf("%s has no metrics", r.Ticket)
		}
		read := r.Metrics.ContextTokensByClass["read"]
		n.readSum += read - r.Metrics.ReadContextTokensUnfiled
		parts = append(parts, fmt.Sprintf("%s read %d (unfiled %d)", r.Ticket, read, r.Metrics.ReadContextTokensUnfiled))
	}
	w.set("drv067-note", n)
	attachText(sr, "read-sum", fmt.Sprintf("%s\nΣ read − unfiled = %d\n", strings.Join(parts, "\n"), n.readSum))
	return nil
}

func m67ThenByFileSum(w *World, sr *StepRun) error {
	m, err := m54Get(w)
	if err != nil {
		return err
	}
	n, _ := w.get("drv067-note").(*m67Note)
	if n == nil {
		return fmt.Errorf("no noted read sum")
	}
	var rep struct {
		Files []metrics.FileHotspot `json:"files"`
	}
	if err := json.Unmarshal([]byte(m.out), &rep); err != nil {
		return fmt.Errorf("parse --by file JSON: %v\n%s", err, m.out)
	}
	sum := 0
	for _, f := range rep.Files {
		sum += f.ContextTokens
	}
	return m54Check(sr, "by-file-sum", map[string]any{"Σ --by file context_tokens": sum, "Σ rows' read context tokens": n.readSum},
		map[string]any{"Σ --by file context_tokens": 12000, "Σ rows' read context tokens": 12000})
}

func m67ThenDraiverClass(w *World, sr *StepRun) error {
	r, err := m57Row(w)
	if err != nil {
		return err
	}
	_, inCalls := r.Metrics.CallsByClass["draiver"]
	_, otherCtx := r.Metrics.ContextTokensByClass["other"]
	return m54Check(sr, "draiver-class", map[string]any{
		"context_tokens_by_class.draiver": r.Metrics.ContextTokensByClass["draiver"],
		"context_tokens_by_class.other":   otherCtx,
		"calls_by_class has draiver":      inCalls,
	}, map[string]any{
		"context_tokens_by_class.draiver": 5000, // brief 4000 + draiver test 1000
		"context_tokens_by_class.other":   false,
		"calls_by_class has draiver":      false, // calls keep their ordinary class
	})
}

func m67ThenTestMetrics(w *World, sr *StepRun) error {
	r, err := m57Row(w)
	if err != nil {
		return err
	}
	v := r.Metrics
	return m54Check(sr, "test-metrics", map[string]any{
		"calls_by_class": v.CallsByClass, "tries_to_first_successful_test": deref(v.TriesToFirstSuccessfulTest),
		"test_failures": v.TestFailures,
	}, map[string]any{
		// go test + draiver test are both test runs; draiver brief stays other.
		"calls_by_class":                 map[string]int{"other": 1, "read": 2, "search": 1, "test": 2, "edit": 1},
		"tries_to_first_successful_test": 1, "test_failures": 0,
	})
}

func m67Share(s metrics.ShareStat) string {
	return fmt.Sprintf("n=%d median=%.4f p90=%.4f tokens=%d total=%.4f", s.N, s.MedianShare, s.P90Share, s.ContextTokens, s.ShareOfTotal)
}

func m67ThenAggregate(w *World, sr *StepRun) error {
	m, err := m54Get(w)
	if err != nil {
		return err
	}
	rep, err := m54Codebase(m)
	if err != nil {
		return err
	}
	if len(rep.Aggregate.Groups) != 1 {
		return fmt.Errorf("want one model group, got %d", len(rep.Aggregate.Groups))
	}
	sh := rep.Aggregate.Groups[0].ContextShares
	got := map[string]any{}
	for _, k := range []string{"draiver", "read", "unattributed"} {
		got[k] = m67Share(sh[k])
	}
	// drv-920: draiver 5000/23500, read 4000/23500, unattributed 10500/23500;
	// drv-921/922: draiver 2000/20500, read 4000/20500, unattributed 10500/20500.
	return m54Check(sr, "context-share-aggregate", got, map[string]any{
		"draiver":      "n=3 median=0.0976 p90=0.2128 tokens=9000 total=0.1395",
		"read":         "n=3 median=0.1951 p90=0.1951 tokens=12000 total=0.1860",
		"unattributed": "n=3 median=0.5122 p90=0.5122 tokens=31500 total=0.4884",
	})
}

func m67ThenCohortShares(w *World, sr *StepRun) error {
	rep, err := m57Split(w)
	if err != nil {
		return err
	}
	share := func(c m57Cohort) any {
		if len(c.Aggregate.Groups) != 1 {
			return fmt.Sprintf("%d groups", len(c.Aggregate.Groups))
		}
		return m67Share(c.Aggregate.Groups[0].ContextShares["draiver"])
	}
	return m54Check(sr, "cohort-shares", map[string]any{"before draiver": share(rep.Split.Before), "after draiver": share(rep.Split.After)},
		map[string]any{
			"before draiver": "n=1 median=0.2128 p90=0.2128 tokens=5000 total=0.2128",
			"after draiver":  "n=2 median=0.0976 p90=0.0976 tokens=4000 total=0.0976",
		})
}
