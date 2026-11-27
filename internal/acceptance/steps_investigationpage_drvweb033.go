package acceptance

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Dawil/draiver/internal/project"
	"github.com/Dawil/draiver/internal/proposal"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
	"github.com/Dawil/draiver/internal/web"
	"github.com/Dawil/draiver/internal/webshot"
)

// drvweb-033 — the investigation page and proposal triage
// (features/codebases/investigation-page.feature). The fixture uses the real
// binary, as the drv-072 steps do, to create two investigations on a git repo: the
// first with two proposals, the second with only a null proposal. A live board
// runs over that data root, with DRAIVER_CONFIG pointed at the fixture's config
// for the binary and the in-process server alike. Triage steps POST the page's
// forms, as a browser would.

func init() {
	for text, fn := range map[string]StepFunc{
		"a board over a codebase with two investigations":                                                   w33GivenBoard,
		"a ticket W33-TAKEN already exists":                                                                 w33GivenTaken,
		"the codebase page lists both investigations with their state, proposal counts and settled counts":  w33ThenCodebaseList,
		"the codebase page offers the command that starts an investigation":                                 w33ThenNewCommand,
		"the first investigation page shows its framing, metrics snapshot, attempt link and both proposals": w33ThenInvestigationPage,
		"I accept the first proposal as ticket W33-1 on the investigation page":                             w33WhenAcceptFirst,
		"ticket W33-1 exists, created from the first proposal":                                              w33ThenTicketCreated,
		"the investigation page shows the first proposal accepted with a link to ticket W33-1":              w33ThenAcceptedShown,
		"I reject the second proposal with a reason on the investigation page":                              w33WhenRejectSecond,
		"the investigation page shows the second proposal rejected with the reason":                         w33ThenRejectedShown,
		"I accept the null proposal on the second investigation page":                                       w33WhenAcceptNull,
		"the second investigation is Done":                                                                  w33ThenSecondDone,
		"the codebase page shows the second investigation Done with its proposal settled":                   w33ThenCodebaseDone,
		"I accept the first proposal as ticket W33-TAKEN on the investigation page":                         w33WhenAcceptTaken,
		"the accept is refused on the page because W33-TAKEN already exists":                                w33ThenRefused,
		"the first proposal is still open and W33-TAKEN is unchanged":                                       w33ThenStillOpen,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

const (
	w33CB       = "cb-w33app"
	w33Title1   = "Where do agents repeat themselves?"
	w33Title2   = "Is the release process sound?"
	w33Prop1    = "Add an AGENTS.md line on migrations"
	w33Prop2    = "Pin the test runner version"
	w33Reason   = "the handbook already covers migrations"
	w33Ticket   = "W33-1"
	w33Taken    = "W33-TAKEN"
	w33FirstSeq = 2 // #1 is the investigation's creation event
	w33NullSeq  = 2
)

type w33Fixture struct {
	d         *d72World // root, config, repo and the binary runner
	lastRes   *http.Response
	lastBody  string
	takenSpec []byte
}

func w33Get(w *World) (*w33Fixture, error) {
	f, _ := w.get("w33").(*w33Fixture)
	if f == nil {
		return nil, fmt.Errorf("no drvweb-033 fixture in scope")
	}
	return f, nil
}

func w33InvPath(n int) string { return fmt.Sprintf("/codebases/%s/investigations/%d", w33CB, n) }

func w33Write(w *World, name, body string) (string, error) {
	p := filepath.Join(mustTemp(w, "w33-body-"), name)
	return p, os.WriteFile(p, []byte(body), 0o644)
}

func w33GivenBoard(w *World, sr *StepRun) error {
	cfgDir := mustTemp(w, "w33-cfg-")
	cfg := filepath.Join(cfgDir, "config.json")
	if err := os.WriteFile(cfg, []byte("{}\n"), 0o644); err != nil {
		return err
	}
	old, had := os.LookupEnv("DRAIVER_CONFIG")
	if err := os.Setenv("DRAIVER_CONFIG", cfg); err != nil {
		return err
	}
	w.defer_(func() {
		if had {
			os.Setenv("DRAIVER_CONFIG", old)
		} else {
			os.Unsetenv("DRAIVER_CONFIG")
		}
	})
	repo := filepath.Join(mustTemp(w, "w33-repo-"), "w33app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		return err
	}
	if err := gitc(repo, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	if err := gitc(repo, "commit", "-q", "--allow-empty", "-m", "init"); err != nil {
		return err
	}
	d := &d72World{root: store.Root{Dir: mustTemp(w, "w33-data-")}, config: cfg, repo: repo}
	f := &w33Fixture{d: d}
	b1, err := w33Write(w, "p1.md", "Add one line to AGENTS.md saying migrations run with `make migrate`.\n\nWhy: W33-A and W33-B escalated the same question.\nEval: evals/migrations flips from failing to passing.\n")
	if err != nil {
		return err
	}
	b2, err := w33Write(w, "p2.md", "Pin the test runner so local and CI runs agree.\n\nWhy: three attempts lost time to a runner upgrade.\n")
	if err != nil {
		return err
	}
	bn, err := w33Write(w, "none.md", "The release process needed no human help across the last ten attempts.\n")
	if err != nil {
		return err
	}
	inv1, inv2 := w33CB+"@1", w33CB+"@2"
	for _, step := range []struct {
		actor string
		args  []string
	}{
		{d72Human, []string{"investigation", "new", repo, "--title", w33Title1}},
		{d72Agent, []string{"propose", w33Prop1, "--body", b1, "--investigation", inv1}},
		{d72Agent, []string{"propose", w33Prop2, "--body", b2, "--investigation", inv1}},
		{d72Human, []string{"investigation", "new", repo, "--title", w33Title2}},
		{d72Agent, []string{"propose", "--none", "--body", bn, "--investigation", inv2}},
	} {
		if _, err := d72Do(d, step.actor, step.args...); err != nil {
			return err
		}
	}
	srv, err := web.New(d.root)
	if err != nil {
		return err
	}
	ts := httptest.NewServer(srv.Handler())
	w.defer_(ts.Close)
	w.set("board", &board{root: d.root, wd: d.root.Dir, srv: ts})
	w.set("w33", f)
	return nil
}

func w33GivenTaken(w *World, sr *StepRun) error {
	f, err := w33Get(w)
	if err != nil {
		return err
	}
	if _, err := d72Do(f.d, d72Human, "new", w33Taken, "--title", "A ticket that already exists", "--repo", f.d.repo); err != nil {
		return err
	}
	f.takenSpec, err = os.ReadFile(f.d.root.SpecPath(w33Taken))
	return err
}

// w33Post submits a triage form as a browser would, without following the
// redirect, and records the response.
func w33Post(w *World, path string, form url.Values) error {
	f, err := w33Get(w)
	if err != nil {
		return err
	}
	b, err := currentBoard(w)
	if err != nil {
		return err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.PostForm(b.url(path), form)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	f.lastRes, f.lastBody = res, string(body)
	return nil
}

func w33WantRedirect(w *World, inv, seq int) error {
	f, err := w33Get(w)
	if err != nil {
		return err
	}
	want := w33InvPath(inv) + "?settled=" + strconv.Itoa(seq)
	if f.lastRes.StatusCode != http.StatusSeeOther || f.lastRes.Header.Get("Location") != want {
		return fmt.Errorf("triage answered %d (Location %q), want 303 to %s:\n%s", f.lastRes.StatusCode, f.lastRes.Header.Get("Location"), want, f.lastBody)
	}
	return nil
}

func w33Proposal(w *World, att string, seq int) (proposal.Proposal, error) {
	b, err := currentBoard(w)
	if err != nil {
		return proposal.Proposal{}, err
	}
	events, err := ticketlog.Read(b.root, w33CB, att)
	if err != nil {
		return proposal.Proposal{}, err
	}
	p, ok := proposal.Find(proposal.Fold(events), seq)
	if !ok {
		return p, fmt.Errorf("no proposal #%d on %s@%s", seq, w33CB, att)
	}
	return p, nil
}

func w33Contains(page, html string, wants ...string) error {
	for _, want := range wants {
		if !strings.Contains(html, want) {
			return fmt.Errorf("%s is missing %q", page, want)
		}
	}
	return nil
}

func w33ThenCodebaseList(w *World, sr *StepRun) error {
	html, err := getHTML(w, "/codebases/"+w33CB)
	if err != nil {
		return err
	}
	if strings.Contains(html, "Not shown yet — this codebase's investigations") {
		return fmt.Errorf("the investigations slot still shows its placeholder")
	}
	if err := w33Contains("the codebase page", html,
		`data-testid="investigation-row-`+w33CB+`@1"`, `href="`+w33InvPath(1)+`"`, w33Title1,
		`data-testid="investigation-row-`+w33CB+`@2"`, `href="`+w33InvPath(2)+`"`, w33Title2,
	); err != nil {
		return err
	}
	// Row 1: two live proposals, none settled; row 2: one (null) proposal.
	for _, c := range []struct{ inv, proposals, settled string }{{"@1", "2", "0"}, {"@2", "1", "0"}} {
		row := html[strings.Index(html, `data-testid="investigation-row-`+w33CB+c.inv+`"`):]
		row = row[:strings.Index(row, "</tr>")]
		if err := w33Contains("investigation row "+c.inv, row,
			`data-testid="investigation-proposals">`+c.proposals+`<`,
			`data-testid="investigation-settled">`+c.settled+`<`,
			`state state-`,
		); err != nil {
			return err
		}
	}
	return shoot(w, sr, "/codebases/"+w33CB, "codebase-investigations", true, `[data-testid="investigation-table"]`, "")
}

func w33ThenNewCommand(w *World, sr *StepRun) error {
	html, err := getHTML(w, "/codebases/"+w33CB)
	if err != nil {
		return err
	}
	b, _ := currentBoard(w)
	want := "investigation new &#39;" + w33CB + "&#39;"
	if err := w33Contains("the codebase page", html, `data-testid="investigation-new-copy"`, want, "--data &#39;"+b.root.Dir+"&#39;"); err != nil {
		return err
	}
	attachText(sr, "investigation-new-command", "The codebase page's copyable command:\n"+html[strings.Index(html, `data-testid="investigation-new-text"`):][:200])
	return nil
}

func w33ThenInvestigationPage(w *World, sr *StepRun) error {
	html, err := getHTML(w, w33InvPath(1))
	if err != nil {
		return err
	}
	if err := w33Contains("the investigation page", html,
		w33Title1, "Framing", "Metrics snapshot", `data-testid="investigation-snapshot"`, "touch_rate",
		`href="/ticket/`+w33CB+`/0001"`, `data-testid="investigation-attempt-link"`,
		`data-testid="proposal-2"`, w33Prop1, "make migrate",
		`data-testid="proposal-3"`, w33Prop2,
		`data-testid="accept-ticket-id"`, `data-testid="reject-reason"`,
		`href="/codebases/`+w33CB+`"`,
	); err != nil {
		return err
	}
	return shoot(w, sr, w33InvPath(1), "investigation-page", true, `[data-testid="investigation-proposals"]`, `[data-testid="investigation-snapshot"] summary`)
}

func w33WhenAcceptFirst(w *World, sr *StepRun) error {
	if err := w33Post(w, w33InvPath(1)+"/proposals/2/accept", url.Values{"ticket_id": {w33Ticket}}); err != nil {
		return err
	}
	return w33WantRedirect(w, 1, w33FirstSeq)
}

func w33ThenTicketCreated(w *World, sr *StepRun) error {
	b, err := currentBoard(w)
	if err != nil {
		return err
	}
	spec, err := os.ReadFile(b.root.SpecPath(w33Ticket))
	if err != nil {
		return fmt.Errorf("ticket %s was not created: %w", w33Ticket, err)
	}
	if err := w33Contains("the new ticket's spec", string(spec), "proposal: "+w33CB+"@1#2", "investigation: "+w33CB+"@1", w33Prop1, "make migrate"); err != nil {
		return err
	}
	p, err := w33Proposal(w, "0001", w33FirstSeq)
	if err != nil {
		return err
	}
	if p.Status != proposal.Accepted || p.Ticket != w33Ticket {
		return fmt.Errorf("the first proposal is %s (ticket %q), want accepted as %s", p.Status, p.Ticket, w33Ticket)
	}
	f, _ := w33Get(w)
	ls, err := d72Do(f.d, d72Human, "proposal", "ls", w33CB+"@1")
	if err != nil {
		return err
	}
	attachText(sr, "ticket-and-proposal-ls", fmt.Sprintf("%s/spec.md:\n%s\n$ draiver proposal ls %s@1\n%s", w33Ticket, spec, w33CB, ls))
	return nil
}

func w33ThenAcceptedShown(w *World, sr *StepRun) error {
	path := w33InvPath(1) + "?settled=2"
	html, err := getHTML(w, path)
	if err != nil {
		return err
	}
	if err := w33Contains("the investigation page", html,
		`data-testid="triage-flash"`, `data-testid="proposal-ticket-link">`+w33Ticket+`<`, `href="/ticket/`+w33Ticket+`"`,
		`data-testid="proposal-ticket-state"`,
	); err != nil {
		return err
	}
	// The first proposal has no triage forms any more; the second still has them.
	first := html[strings.Index(html, `data-testid="proposal-2"`):strings.Index(html, `data-testid="proposal-3"`)]
	if strings.Contains(first, `data-testid="proposal-triage"`) {
		return fmt.Errorf("the accepted proposal still offers triage")
	}
	return shoot(w, sr, path, "proposal-accepted", true, `[data-testid="proposal-ticket-link"]`, "")
}

func w33WhenRejectSecond(w *World, sr *StepRun) error {
	if err := w33Post(w, w33InvPath(1)+"/proposals/3/reject", url.Values{"reason": {w33Reason}}); err != nil {
		return err
	}
	return w33WantRedirect(w, 1, 3)
}

func w33ThenRejectedShown(w *World, sr *StepRun) error {
	p, err := w33Proposal(w, "0001", 3)
	if err != nil {
		return err
	}
	if p.Status != proposal.Rejected || p.Reason != w33Reason {
		return fmt.Errorf("the second proposal is %s with reason %q, want rejected with %q", p.Status, p.Reason, w33Reason)
	}
	path := w33InvPath(1) + "?settled=3"
	html, err := getHTML(w, path)
	if err != nil {
		return err
	}
	if err := w33Contains("the investigation page", html, `data-testid="proposal-reason">`+w33Reason+`<`, "Rejected by human:webui"); err != nil {
		return err
	}
	return shoot(w, sr, path, "proposal-rejected", true, `[data-testid="proposal-reason"]`, "")
}

func w33WhenAcceptNull(w *World, sr *StepRun) error {
	html, err := getHTML(w, w33InvPath(2))
	if err != nil {
		return err
	}
	if err := w33Contains("the second investigation page", html, `data-testid="proposal-null"`, "no intervention recommended", proposal.NullTitle); err != nil {
		return err
	}
	if strings.Contains(html, `data-testid="accept-ticket-id"`) {
		return fmt.Errorf("the null proposal asks for a ticket ID")
	}
	if err := w33Post(w, w33InvPath(2)+"/proposals/2/accept", url.Values{}); err != nil {
		return err
	}
	return w33WantRedirect(w, 2, w33NullSeq)
}

func w33ThenSecondDone(w *World, sr *StepRun) error {
	b, err := currentBoard(w)
	if err != nil {
		return err
	}
	a, err := project.LoadAttempt(b.root, w33CB, "0002")
	if err != nil {
		return err
	}
	if a.State != project.Done {
		return fmt.Errorf("the second investigation is %s, want Done", a.State)
	}
	path := w33InvPath(2) + "?settled=2"
	html, err := getHTML(w, path)
	if err != nil {
		return err
	}
	if err := w33Contains("the second investigation page", html, `state state-Done" data-testid="investigation-state"`, "nothing needs doing"); err != nil {
		return err
	}
	return shoot(w, sr, path, "null-proposal-settled", true, `[data-testid="proposal-verdict"]`, "")
}

func w33ThenCodebaseDone(w *World, sr *StepRun) error {
	html, err := getHTML(w, "/codebases/"+w33CB)
	if err != nil {
		return err
	}
	row := html[strings.Index(html, `data-testid="investigation-row-`+w33CB+`@2"`):]
	row = row[:strings.Index(row, "</tr>")]
	if err := w33Contains("investigation row @2", row, `state-Done`, `data-testid="investigation-settled">1<`); err != nil {
		return err
	}
	return shoot(w, sr, "/codebases/"+w33CB, "codebase-investigation-done", true, `[data-testid="investigation-table"]`, "")
}

func w33WhenAcceptTaken(w *World, sr *StepRun) error {
	return w33Post(w, w33InvPath(1)+"/proposals/2/accept", url.Values{"ticket_id": {w33Taken}})
}

func w33ThenRefused(w *World, sr *StepRun) error {
	f, err := w33Get(w)
	if err != nil {
		return err
	}
	if f.lastRes.StatusCode != http.StatusConflict {
		return fmt.Errorf("accepting under an existing ID answered %d, want 409:\n%s", f.lastRes.StatusCode, f.lastBody)
	}
	if err := w33Contains("the refusal page", f.lastBody,
		`data-testid="triage-error"`, "already exists", `value="`+w33Taken+`"`,
	); err != nil {
		return err
	}
	// Screenshot the refusal as the browser shows it: the page re-submits the same
	// form (refused again, writing nothing) and renders the 409 response.
	b, err := currentBoard(w)
	if err != nil {
		return err
	}
	action := w33InvPath(1) + "/proposals/2/accept"
	probe := fmt.Sprintf(`(async () => {
  const res = await fetch(%q, {method: 'POST', body: new URLSearchParams({ticket_id: %q})});
  const html = await res.text();
  document.open(); document.write(html); document.close();
  await new Promise(r => setTimeout(r, 500));
  document.querySelector('[data-testid="triage-error"]').scrollIntoView({block: 'center'});
  return res.status;
})()`, action, w33Taken)
	return capture(sr, b.url(w33InvPath(1)), "accept-refused-existing-id", webshot.Options{
		Width: 1280, Height: 900, FullPage: true, WaitSelector: `[data-testid="accept-form"]`, Probe: probe,
	})
}

func w33ThenStillOpen(w *World, sr *StepRun) error {
	f, err := w33Get(w)
	if err != nil {
		return err
	}
	p, err := w33Proposal(w, "0001", w33FirstSeq)
	if err != nil {
		return err
	}
	if p.Status != proposal.Open {
		return fmt.Errorf("the first proposal is %s, want still open", p.Status)
	}
	spec, err := os.ReadFile(f.d.root.SpecPath(w33Taken))
	if err != nil {
		return err
	}
	if string(spec) != string(f.takenSpec) {
		return fmt.Errorf("%s's spec changed:\n%s", w33Taken, spec)
	}
	ids, err := f.d.root.ListAttempts(w33Taken)
	if err != nil {
		return err
	}
	if len(ids) != 1 {
		return fmt.Errorf("%s has %d attempts, want 1", w33Taken, len(ids))
	}
	ls, err := d72Do(f.d, d72Human, "proposal", "ls", w33CB+"@1")
	if err != nil {
		return err
	}
	if out, _ := exec.Command("git", "-C", f.d.repo, "status", "--short").Output(); len(out) > 0 {
		return fmt.Errorf("the codebase repo was written to:\n%s", out)
	}
	attachText(sr, "proposal-ls-after-refusal", "$ draiver proposal ls "+w33CB+"@1\n"+ls)
	return nil
}
