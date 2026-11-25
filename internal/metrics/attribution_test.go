package metrics

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/agent"
)

// drv-067: the context class splits the agent's own `draiver …` commands out of
// other/test in the token maps, while the call's class is unchanged.
func TestContextClassDraiver(t *testing.T) {
	cases := []struct {
		cmd          string
		class, ctxCl Class
	}{
		{"draiver brief drv-1", ClassOther, ClassDraiver},
		{"draiver recall drv-1 14 | grep foo", ClassOther, ClassDraiver},
		{"DRAIVER_ATTEMPT=0001 draiver log drv-1 --type note \"x\"", ClassOther, ClassDraiver},
		{"cd sub && draiver status", ClassOther, ClassDraiver},
		{"draiver test unit", ClassTest, ClassDraiver},
		{"draiver test --detach && draiver park drv-1", ClassTest, ClassDraiver},
		{"git add -A && git commit -m x && draiver test --log", ClassTest, ClassDraiver},
		{"echo start; draiver messages", ClassOther, ClassDraiver},
		{"/usr/local/bin/draiver review drv-1 \"done\"", ClassOther, ClassDraiver},
		{"draiver log drv-1 --type decision \"$(cat <<'MD'\nChose X\nMD\n)\"", ClassOther, ClassDraiver},
		// the class-deciding segment is not draiver
		{"go test ./... && draiver test --log", ClassTest, ClassTest},
		{"git push -u origin HEAD && draiver review drv-1 \"x\"", ClassVCS, ClassVCS},
		{"draiver brief drv-1; go build ./...", ClassBuild, ClassBuild},
		{"cat draiver.md", ClassRead, ClassRead},
		{"grep -rn draiver internal", ClassSearch, ClassSearch},
	}
	for _, c := range cases {
		got := ClassifyBash(c.cmd)
		if got.Class != c.class || got.ContextClass() != c.ctxCl {
			t.Errorf("%q: class %s / context %s, want %s / %s", c.cmd, got.Class, got.ContextClass(), c.class, c.ctxCl)
		}
	}
	if got := Classify("Read", json.RawMessage(`{"file_path":"/w/a"}`)).ContextClass(); got != ClassRead {
		t.Errorf("Read context class = %s", got)
	}
}

// attrScript folds a small synthetic transcript with mixed classes.
type attrScript struct {
	t  *testing.T
	st *State
	n  int
}

func (a *attrScript) call(tool, input string, result int, parent string) {
	a.n++
	id := "t" + strings.Repeat("x", a.n)
	a.st.Step(agent.Event{Kind: agent.EventToolCall, ParentToolID: parent, Tool: &agent.ToolEvent{ID: id, Name: tool, Input: json.RawMessage(input)}})
	a.st.Step(agent.Event{Kind: agent.EventToolResult, ParentToolID: parent, Tool: &agent.ToolEvent{ID: id, Name: tool, Result: strings.Repeat("r", result)}})
}

func (a *attrScript) bash(cmd string, result int) {
	in, _ := json.Marshal(map[string]string{"command": cmd})
	a.call("Bash", string(in), result, "")
}

func (a *attrScript) request(ctx int) {
	a.n++
	a.st.Step(agent.Event{Kind: agent.EventUsage, MessageID: "m" + strings.Repeat("x", a.n), Usage: &agent.Usage{InputTokens: ctx, ContextTokens: ctx}})
}

// TestContextAttributionByClass folds a transcript whose deltas span several results
// of different classes, the prompt floor, a delta with no result, a subagent, a
// compaction and a resumed segment, and checks every bucket by hand.
func TestContextAttributionByClass(t *testing.T) {
	a := &attrScript{t: t, st: NewState()}
	a.st.Step(agent.Event{Kind: agent.EventSystem, Cwd: "/w", SessionID: "s1"})
	a.request(10000) // the floor: unattributed

	// One delta (7000) over four results of four classes, by characters.
	a.call("Read", `{"file_path":"/w/a.go"}`, 3000, "") // read 3000 → a.go
	a.bash("go test ./...", 1000)                       // test 1000
	a.bash("draiver brief drv-1", 2000)                 // draiver 2000
	a.call("Grep", `{"pattern":"foo"}`, 1000, "")       // search 1000
	a.request(17000)

	a.request(17500) // no result in between: 500 unattributed

	// One delta (4000): a two-file read, a read outside the repo, `draiver test`.
	a.bash("cat a.go b.go", 2000)        // read 2000 → a.go 1000, b.go 1000
	a.bash("cat /tmp/scratch.txt", 1000) // read 1000, no in-repo file: unfiled
	a.bash("draiver test unit", 1000)    // draiver 1000 (still a test run)
	a.request(21500)

	// A subagent: only its final result enters the main context.
	a.call("Task", `{"prompt":"look"}`, 500, "")
	a.call("Read", `{"file_path":"/w/c.go"}`, 9999, "task-1") // inside the subagent
	a.st.Step(agent.Event{Kind: agent.EventUsage, MessageID: "sub", ParentToolID: "task-1", Usage: &agent.Usage{ContextTokens: 90000}})
	a.request(22000) // subagent 500

	a.request(5000) // compaction: no growth
	a.call("Edit", `{"file_path":"/w/a.go","old_string":"x","new_string":"y"}`, 100, "")
	a.request(5100) // edit 100

	// A resumed segment of the same session: growth since its last request, unattributed.
	a.st.Step(agent.Event{Kind: agent.EventSystem, Cwd: "/w", SessionID: "s1"})
	a.request(5600)

	got := a.st.Finalize(Diff{})
	want := map[string]int{"read": 6000, "test": 1000, "draiver": 3000, "search": 1000, "subagent": 500, "edit": 100}
	if !reflect.DeepEqual(got.ContextTokensByClass, want) {
		t.Errorf("context_tokens_by_class = %v, want %v", got.ContextTokensByClass, want)
	}
	wantChars := map[string]int{"read": 6000, "test": 1000, "draiver": 3000, "search": 1000, "subagent": 500, "edit": 100}
	if !reflect.DeepEqual(got.ResultCharsByClass, wantChars) {
		t.Errorf("result_chars_by_class = %v, want %v", got.ResultCharsByClass, wantChars)
	}
	if got.ContextTokensUnattributed != 11000 || got.ContextGrowthTokens != 22600 {
		t.Errorf("unattributed %d growth %d, want 11000 / 22600", got.ContextTokensUnattributed, got.ContextGrowthTokens)
	}
	sum := got.ContextTokensUnattributed
	for _, n := range got.ContextTokensByClass {
		sum += n
	}
	if sum != got.ContextGrowthTokens {
		t.Errorf("classes + unattributed = %d, growth %d", sum, got.ContextGrowthTokens)
	}

	// read agrees with the per-file attribution, plus the unfiled part.
	files, fileSum := map[string]int{}, 0
	for _, f := range got.Files {
		files[f.Path] = f.ContextTokens
		fileSum += f.ContextTokens
	}
	if !reflect.DeepEqual(files, map[string]int{"a.go": 4000, "b.go": 1000, "c.go": 0}) {
		t.Errorf("per-file context_tokens = %v", files)
	}
	if got.ReadContextTokensUnfiled != 1000 || fileSum+got.ReadContextTokensUnfiled != got.ContextTokensByClass["read"] {
		t.Errorf("read %d != files %d + unfiled %d", got.ContextTokensByClass["read"], fileSum, got.ReadContextTokensUnfiled)
	}

	// calls_by_class and the test metrics are unchanged: `draiver test` is a test run.
	if got.CallsByClass["test"] != 2 || got.CallsByClass["other"] != 1 || got.CallsByClass["draiver"] != 0 {
		t.Errorf("calls_by_class = %v", got.CallsByClass)
	}
	if deref(got.TriesToFirstSuccessfulTest) != 1 {
		t.Errorf("tries_to_first_successful_test = %v", deref(got.TriesToFirstSuccessfulTest))
	}
}

// A delta's rounding remainder goes to the last result, so nothing is lost.
func TestContextAttributionRounding(t *testing.T) {
	a := &attrScript{t: t, st: NewState()}
	a.st.Step(agent.Event{Kind: agent.EventSystem, Cwd: "/w", SessionID: "s"})
	a.request(100)
	a.bash("ls", 1)
	a.bash("git status", 1)
	a.bash("cat a b c", 1)
	a.request(201) // 101 over three equal results: 33, 33, 35 → a 11, b 11, c 13
	got := a.st.Finalize(Diff{})
	if want := map[string]int{"search": 33, "vcs": 33, "read": 35}; !reflect.DeepEqual(got.ContextTokensByClass, want) {
		t.Fatalf("by class = %v, want %v", got.ContextTokensByClass, want)
	}
	files := map[string]int{}
	for _, f := range got.Files {
		files[f.Path] = f.ContextTokens
	}
	if want := map[string]int{"a": 11, "b": 11, "c": 13}; !reflect.DeepEqual(files, want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
}

// The codebase aggregate reports each class's share per attempt (median, p90) and the
// summed totals, with unattributed as its own key.
func TestContextShares(t *testing.T) {
	row := func(growth, unattr int, by map[string]int) Row {
		return Row{MetricsVersion: Version, Metrics: &Values{Transcript: Transcript{
			ContextGrowthTokens: growth, ContextTokensUnattributed: unattr, ContextTokensByClass: by,
			ResultCharsByClass: map[string]int{"read": 10},
		}}}
	}
	rows := []Row{
		row(1000, 500, map[string]int{"read": 400, "test": 100}),
		row(2000, 1000, map[string]int{"read": 200, "draiver": 800}),
		row(0, 0, nil), // no transcript growth: left out
		{},             // no metrics
	}
	got := ContextShares(rows)
	want := map[string]ShareStat{
		"read":         {N: 2, MedianShare: 0.25, P90Share: 0.4, ContextTokens: 600, ResultChars: 20, ShareOfTotal: 0.2},
		"test":         {N: 2, MedianShare: 0.05, P90Share: 0.1, ContextTokens: 100, ShareOfTotal: 100.0 / 3000},
		"draiver":      {N: 2, MedianShare: 0.2, P90Share: 0.4, ContextTokens: 800, ShareOfTotal: 800.0 / 3000},
		"unattributed": {N: 2, MedianShare: 0.5, P90Share: 0.5, ContextTokens: 1500, ShareOfTotal: 0.5},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("shares = %+v\nwant %+v", got, want)
	}
	if ContextShares([]Row{row(0, 0, nil)}) != nil {
		t.Fatal("no growth must give no shares")
	}
}
