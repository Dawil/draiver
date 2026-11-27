package web

import (
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// TestCodebaseListShowsEveryCodebase pins the list page (drvweb-032): every repo
// path an attempt records is listed — registered by the GET itself, like
// `codebase ls` — with its attempt count, the number landed in Done, and the date
// of its latest attempt.
func TestCodebaseListShowsEveryCodebase(t *testing.T) {
	isolateConfig(t)
	root := seedBoard(t)
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/alpha", "main")
	writeAttemptMeta(t, root, "PROJ-2", "0001", "/tmp/alpha", "main")
	writeAttemptMeta(t, root, "PROJ-1", "0001", "/tmp/beta", "main")
	if _, err := ticketlog.Append(root, "PROJ-2", "0001", event.Event{Type: "done", Actor: "human:x", Body: "landed"}); err != nil {
		t.Fatal(err)
	}
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	board := get(t, h, "/").Body.String()
	if !strings.Contains(board, `data-testid="codebases-link" href="/codebases"`) {
		t.Error("the board should carry a Codebases nav entry")
	}

	rr := get(t, h, "/codebases")
	if rr.Code != 200 {
		t.Fatalf("GET /codebases = %d\n%s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	alpha := rowOf(t, body, "cb-alpha")
	for _, want := range []string{`href="/codebases/cb-alpha"`, `<code data-testid="codebase-path">/tmp/alpha</code>`,
		`data-testid="codebase-attempts">2<`, `data-testid="codebase-landed">1<`, `<time datetime="`} {
		if !strings.Contains(alpha, want) {
			t.Errorf("cb-alpha row missing %q\n%s", want, alpha)
		}
	}
	beta := rowOf(t, body, "cb-beta")
	if !strings.Contains(beta, `data-testid="codebase-attempts">1<`) || !strings.Contains(beta, `data-testid="codebase-landed">0<`) {
		t.Errorf("cb-beta row counts wrong\n%s", beta)
	}
}

// TestCodebaseShowListsAttemptsAndSlots pins the show page: the codebase's
// attempts link to their attempt pages, other repos' attempts are absent, and the
// touch-rate and investigations slots are present but empty.
func TestCodebaseShowListsAttemptsAndSlots(t *testing.T) {
	isolateConfig(t)
	root := seedBoard(t)
	writeAttemptMeta(t, root, "PROJ-3", "0001", "/tmp/alpha", "main")
	writeAttemptMeta(t, root, "PROJ-1", "0001", "/tmp/beta", "main")
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	get(t, h, "/codebases") // registers both
	body := get(t, h, "/codebases/cb-alpha").Body.String()
	for _, want := range []string{
		`data-testid="codebase-attempt-PROJ-3-0001"`, `href="/ticket/PROJ-3/0001"`,
		`data-testid="codebase-slot-touch-rate"`, `data-testid="codebase-slot-investigations"`,
		`data-testid="codebase-settings"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("show page missing %q", want)
		}
	}
	if strings.Contains(body, `codebase-attempt-PROJ-1-0001`) {
		t.Error("another codebase's attempt is listed")
	}
	if rr := get(t, h, "/codebases/cb-nope"); rr.Code != 404 {
		t.Errorf("unknown codebase = %d, want 404", rr.Code)
	}
}

// rowOf returns the list-page row for a codebase ID.
func rowOf(t *testing.T, body, id string) string {
	t.Helper()
	i := strings.Index(body, `data-testid="codebase-row-`+id+`"`)
	if i < 0 {
		t.Fatalf("no row for %s\n%s", id, body)
	}
	j := strings.Index(body[i:], "</tr>")
	return body[i : i+j]
}
