package brief

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// seedForLedger writes a ticket's spec + one attempt's meta (carrying repo) + a
// created event — enough for Build/LoadAttempt to resolve its repo and type.
func seedForLedger(t *testing.T, root store.Root, id, title, ticketType, repo string) {
	t.Helper()
	const att = "0001"
	if err := root.EnsureAttemptDirs(id, att); err != nil {
		t.Fatal(err)
	}
	typeLine := ""
	if ticketType != "" {
		typeLine = "type: " + ticketType + "\n"
	}
	spec := fmt.Sprintf("---\nid: %s\ntitle: %s\n%s---\n\n# %s\n", id, title, typeLine, title)
	if err := os.WriteFile(root.SpecPath(id), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf("---\nid: %s\nticket: %s\nrepo: %s\nbase: main\n---\n", att, id, repo)
	if err := os.WriteFile(root.AttemptMetaPath(id, att), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ticketlog.Append(root, id, att, event.Event{Type: "created", Actor: "a"}); err != nil {
		t.Fatal(err)
	}
}

// TestBuildNoCodebaseBeliefRetrieval (drv-075): the codebase-scoped belief
// pointer is gone. A ticket whose repo also carries a (retired) `type: codebase`
// ledger gets no ledger section and none of the ledger's facts, while its own
// per-ticket continuity — its live facts, supersede — is unchanged.
func TestBuildNoCodebaseBeliefRetrieval(t *testing.T) {
	root := store.Root{Dir: t.TempDir()}
	seedForLedger(t, root, "LED-1", "App ledger", "codebase", "/repo/app")
	if _, err := ticketlog.Append(root, "LED-1", "0001", event.Event{Type: "gotcha", Actor: "a", Body: "LEDGERFACT never surfaces in another ticket"}); err != nil {
		t.Fatal(err)
	}
	seedForLedger(t, root, "PROJ-1", "Wire auth", "", "/repo/app")
	old, _ := ticketlog.Append(root, "PROJ-1", "0001", event.Event{Type: "decision", Actor: "a", Body: "Chose cookies"})
	ticketlog.Append(root, "PROJ-1", "0001", event.Event{Type: "decision", Actor: "a", Body: "Chose tokens instead", Supersedes: []int{old.Seq}})

	out, err := Build(root, "PROJ-1", "0001")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"Codebase ledger", "LED-1", "LEDGERFACT", "Chose cookies"} {
		if strings.Contains(out, bad) {
			t.Errorf("brief contains %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "Chose tokens instead") {
		t.Errorf("brief lost the ticket's own live fact:\n%s", out)
	}
}
