package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// seedKindBoard is seedBoard (PROJ-1..3) plus two investigations of cb-acme
// (drv-071): @1 Running, @2 with an open escalation (Needs-me).
func seedKindBoard(t *testing.T) http.Handler {
	t.Helper()
	root := seedBoard(t)
	cb := codebase.Codebase{ID: "cb-acme", Path: t.TempDir()}
	for _, title := range []string{"Where do agents get stuck?", "Why do reviews bounce?"} {
		if _, err := investigation.Create(root, investigation.New{Codebase: cb, Title: title, Actor: "human:test"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ticketlog.Append(root, "cb-acme", "0002", event.Event{Type: "escalation", Actor: "agent:x", Body: "which trunk?"}); err != nil {
		t.Fatal(err)
	}
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

func TestKindChipsFilterBoardAndCounts(t *testing.T) {
	h := seedKindBoard(t)
	cases := []struct {
		path                   string
		running, stuck, review string
		wantInv, wantTicket    bool
		ticketsOn, investigOn  string
	}{
		// Both: Running PROJ-1/0002, PROJ-3, cb@1; Stuck PROJ-1/0001, cb@2; Review PROJ-2.
		{"/board", "3", "2", "1", true, true, "true", "true"},
		{"/board?view=code&kind=investigations", "1", "1", "0", true, false, "false", "true"},
		{"/board?view=code&kind=tickets", "2", "1", "1", false, true, "true", "false"},
	}
	for _, c := range cases {
		body := get(t, h, c.path).Body.String()
		for col, n := range map[string]string{"running": c.running, "stuck": c.stuck, "review": c.review} {
			if !strings.Contains(body, `data-testid="count-`+col+`">`+n+`<`) {
				t.Errorf("%s: %s count want %s", c.path, col, n)
			}
		}
		if got := strings.Contains(body, `data-testid="card-cb-acme-0002"`); got != c.wantInv {
			t.Errorf("%s: investigation card present=%v, want %v", c.path, got, c.wantInv)
		}
		if got := strings.Contains(body, `data-testid="card-PROJ-3-0001"`); got != c.wantTicket {
			t.Errorf("%s: ticket card present=%v, want %v", c.path, got, c.wantTicket)
		}
		// The chip counts are independent of the filter.
		for _, want := range []string{
			`data-testid="count-kind-tickets">4<`, `data-testid="count-kind-investigations">2<`,
			`data-testid="kind-chip-tickets" data-on="` + c.ticketsOn + `"`,
			`data-testid="kind-chip-investigations" data-on="` + c.investigOn + `"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", c.path, want)
			}
		}
	}
}

func TestInvestigationCardMarkedWithAddressAndFraming(t *testing.T) {
	body := get(t, seedKindBoard(t), "/board").Body.String()
	for _, want := range []string{
		`data-testid="investigation-badge-cb-acme-0001"`,
		`data-testid="inv-addr-cb-acme-0002">cb-acme@2<`,
		"Why do reviews bounce?",
		`href="/ticket/cb-acme/0001"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("board missing %q", want)
		}
	}
	if strings.Contains(body, `data-testid="investigation-badge-PROJ-3-0001"`) {
		t.Error("an ordinary ticket is marked an investigation")
	}
}

func TestKindChipHrefsAndPollURL(t *testing.T) {
	h := seedKindBoard(t)
	both := get(t, h, "/").Body.String()
	// Both on: each chip switches its own kind off.
	for _, want := range []string{
		`href="/?kind=investigations&amp;view=code"`,
		`href="/?kind=tickets&amp;view=code"`,
		`hx-get="/board?view=code"`,
	} {
		if !strings.Contains(both, want) {
			t.Errorf("both-on page missing %q", want)
		}
	}
	only := get(t, h, "/?view=code&kind=investigations").Body.String()
	// The poll URL keeps the filter; the off chip turns both back on; the lone-on chip is locked.
	for _, want := range []string{
		`hx-get="/board?kind=investigations&amp;view=code"`,
		`href="/?view=code"`,
		`aria-disabled="true"`,
	} {
		if !strings.Contains(only, want) {
			t.Errorf("investigations-only page missing %q", want)
		}
	}
	// The ledgers view has no kind chips.
	if strings.Contains(get(t, h, "/?view=ledgers").Body.String(), `data-testid="kind-chips"`) {
		t.Error("ledgers view renders kind chips")
	}
}

func TestFilterFromCurrentURLKeepsKind(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/board/sort", nil)
	r.Header.Set("HX-Current-URL", "http://x/?view=code&kind=tickets")
	if f := filterFromCurrentURL(r); f.View != viewCode || f.Kind != kindTickets {
		t.Fatalf("filterFromCurrentURL = %+v", f)
	}
}
