package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/proposal"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// TestInvestigationTriageGuards pins drvweb-033's guards: a cross-origin triage is
// refused, an unknown investigation or proposal is 404, and an accept with no
// ticket ID is refused on the page (409) without settling the proposal.
func TestInvestigationTriageGuards(t *testing.T) {
	isolateConfig(t)
	root := seedBoard(t)
	reg, _, err := codebase.Sync(root, []string{"/tmp/w33unit"})
	if err != nil {
		t.Fatal(err)
	}
	cb := reg.Codebases[0]
	inv, err := investigation.Create(root, investigation.New{Codebase: cb, Title: "Why?", Actor: "human:test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ticketlog.Append(root, cb.ID, inv.Attempt, event.Event{
		Type: proposal.TypeProposal, Actor: "agent:test", Body: proposal.ProposalBody("Do a thing", "Because."),
	}); err != nil {
		t.Fatal(err)
	}
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	page := "/codebases/" + cb.ID + "/investigations/1"

	post := func(path string, form url.Values, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	same := "http://example.com"

	if rr := get(t, h, page); rr.Code != 200 || !strings.Contains(rr.Body.String(), "Do a thing") {
		t.Fatalf("GET %s = %d", page, rr.Code)
	}
	if rr := get(t, h, "/codebases/"+cb.ID); !strings.Contains(rr.Body.String(), `href="`+page+`"`) {
		t.Errorf("codebase page does not link the investigation")
	}
	if rr := post(page+"/proposals/2/reject", nil, "http://evil.example"); rr.Code != http.StatusForbidden {
		t.Errorf("cross-origin reject = %d, want 403", rr.Code)
	}
	for _, p := range []string{"/codebases/" + cb.ID + "/investigations/9", "/codebases/cb-nope/investigations/1"} {
		if rr := get(t, h, p); rr.Code != 404 {
			t.Errorf("GET %s = %d, want 404", p, rr.Code)
		}
	}
	if rr := post(page+"/proposals/7/accept", url.Values{"ticket_id": {"X-1"}}, same); rr.Code != 404 {
		t.Errorf("accept of a missing proposal = %d, want 404", rr.Code)
	}
	rr := post(page+"/proposals/2/accept", url.Values{}, same)
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), `data-testid="triage-error"`) {
		t.Errorf("accept without an ID = %d, want 409 with the error shown", rr.Code)
	}
	events, err := ticketlog.Read(root, cb.ID, inv.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := proposal.Find(proposal.Fold(events), 2); p.Status != proposal.Open {
		t.Errorf("proposal is %s after refused triages, want open", p.Status)
	}
}
