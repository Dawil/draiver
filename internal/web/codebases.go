package web

import (
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/project"
)

// Codebase pages (drvweb-032): GET /codebases lists every registered codebase
// (drv-069) and GET /codebases/{id} shows one — its repo settings (the editable
// panel that used to sit on the attempt page), its attempts, and empty slots later
// tickets fill (touch rate, drv-070). Its investigations slot is drvweb-033
// (investigations.go).
//
// Both GETs register any repo path an attempt records but the registry lacks,
// through the gateway (s.gw.SyncCodebases) — the same implicit registration
// `draiver codebase ls` performs — so the list never misses a codebase and the web
// layer never writes codebases.json itself. The attempt page only reads the
// registry (codebaseRef), so a poll never writes.

// codebaseRowVM is one row of the list page and the header of the show page.
type codebaseRowVM struct {
	ID       string
	Path     string
	Href     string
	Attempts int
	Landed   int    // attempts whose state is Done
	Latest   string // date of the newest attempt, YYYY-MM-DD; "" when none
	LatestTS string // RFC 3339 for <time datetime>
}

// codebaseListVM drives codebases.html.
type codebaseListVM struct {
	FaviconHref string
	Codebases   []codebaseRowVM
}

// codebaseAttemptVM is one attempt row on the show page.
type codebaseAttemptVM struct {
	Ticket   string
	ID       string
	Title    string
	Href     string
	State    project.State
	Archived bool
	Started  string
	start    time.Time
}

// codebaseShowVM drives codebase.html.
type codebaseShowVM struct {
	FaviconHref string
	Codebase    codebaseRowVM
	Settings    repoSettingsVM
	Attempts    []codebaseAttemptVM
	// Investigations fills the investigations slot (drvweb-033).
	Investigations investigationsSlotVM
}

// codebaseHref is the show page's URL for a codebase ID.
func codebaseHref(id string) string { return "/codebases/" + url.PathEscape(id) }

// codebaseSettingsAction is the repo-settings panel's POST target for a codebase.
func codebaseSettingsAction(id string) string { return codebaseHref(id) + "/repo-settings" }

// lookupCodebase finds a registered codebase by ID, reading the registry only.
func (s *Server) lookupCodebase(id string) (codebase.Codebase, bool, error) {
	reg, err := codebase.Load(s.root)
	if err != nil {
		return codebase.Codebase{}, false, err
	}
	c, ok := reg.ByID(id)
	return c, ok, nil
}

// codebaseRef is the attempt page's link to its codebase: the registered codebase
// for repo, read-only (no registration on a page that polls). ok is false when the
// repo is blank or not registered yet; the page then links to the list, whose GET
// registers it.
type codebaseRefVM struct {
	ID   string
	Href string
	OK   bool
}

func (s *Server) codebaseRef(repo string) codebaseRefVM {
	if codebase.NormalizePath(repo) == "" {
		return codebaseRefVM{Href: "/codebases"}
	}
	reg, err := codebase.Load(s.root)
	if err != nil {
		return codebaseRefVM{Href: "/codebases"}
	}
	c, ok := reg.ByPath(repo)
	if !ok {
		return codebaseRefVM{Href: "/codebases"}
	}
	return codebaseRefVM{ID: c.ID, Href: codebaseHref(c.ID), OK: true}
}

// codebaseAttempts groups attempts by normalized repo path. Investigations
// (drv-071) are left out, as `metrics --codebase` leaves them out: they get their
// own slot on the show page (drvweb-033).
func codebaseAttempts(all []project.Attempt) map[string][]project.Attempt {
	out := map[string][]project.Attempt{}
	for _, a := range all {
		if a.Type == project.TypeInvestigation {
			continue
		}
		if p := codebase.NormalizePath(a.Repo); p != "" {
			out[p] = append(out[p], a)
		}
	}
	return out
}

// attemptStart is when an attempt began: its first event's timestamp.
func attemptStart(a project.Attempt) time.Time {
	if len(a.Events) == 0 {
		return time.Time{}
	}
	return a.Events[0].TS
}

func codebaseRow(c codebase.Codebase, atts []project.Attempt) codebaseRowVM {
	row := codebaseRowVM{ID: c.ID, Path: c.Path, Href: codebaseHref(c.ID), Attempts: len(atts)}
	var latest time.Time
	for _, a := range atts {
		if a.State == project.Done {
			row.Landed++
		}
		if t := attemptStart(a); t.After(latest) {
			latest = t
		}
	}
	if !latest.IsZero() {
		row.Latest = latest.Local().Format("2006-01-02")
		row.LatestTS = latest.Format(time.RFC3339)
	}
	return row
}

// loadCodebases registers missing codebases and loads every attempt, grouped.
func (s *Server) loadCodebases() (codebase.Registry, map[string][]project.Attempt, error) {
	reg, _, err := s.gw.SyncCodebases()
	if err != nil {
		return codebase.Registry{}, nil, err
	}
	all, err := project.LoadAll(s.root)
	if err != nil {
		return codebase.Registry{}, nil, err
	}
	return reg, codebaseAttempts(all), nil
}

func (s *Server) handleCodebases(w http.ResponseWriter, r *http.Request) {
	reg, byPath, err := s.loadCodebases()
	if err != nil {
		s.fail(w, err)
		return
	}
	vm := codebaseListVM{FaviconHref: s.faviconHref()}
	for _, c := range reg.Codebases {
		vm.Codebases = append(vm.Codebases, codebaseRow(c, byPath[codebase.NormalizePath(c.Path)]))
	}
	s.render(w, "codebases.html", vm)
}

func (s *Server) handleCodebase(w http.ResponseWriter, r *http.Request) {
	reg, byPath, err := s.loadCodebases()
	if err != nil {
		s.fail(w, err)
		return
	}
	c, ok := reg.ByID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	atts := byPath[codebase.NormalizePath(c.Path)]
	vm := codebaseShowVM{
		FaviconHref:    s.faviconHref(),
		Codebase:       codebaseRow(c, atts),
		Settings:       s.repoSettingsPanel(c.Path, codebaseSettingsAction(c.ID)),
		Investigations: s.investigationsSlot(c.ID),
	}
	for _, a := range atts {
		start := attemptStart(a)
		row := codebaseAttemptVM{
			Ticket: a.Ticket, ID: a.ID, Title: a.Title,
			Href:  "/ticket/" + url.PathEscape(a.Ticket) + "/" + url.PathEscape(a.ID),
			State: a.State, Archived: a.Archived, start: start,
		}
		if !start.IsZero() {
			row.Started = start.Local().Format("2006-01-02")
		}
		vm.Attempts = append(vm.Attempts, row)
	}
	// Newest first; ties (and undated attempts) fall back to ticket/attempt order.
	sort.SliceStable(vm.Attempts, func(i, j int) bool {
		a, b := vm.Attempts[i], vm.Attempts[j]
		if !a.start.Equal(b.start) {
			return a.start.After(b.start)
		}
		if a.Ticket != b.Ticket {
			return a.Ticket < b.Ticket
		}
		return a.ID < b.ID
	})
	s.render(w, "codebase.html", vm)
}

// repoSettingsSummaryVM drives the attempt page's read-only "repo-settings-summary"
// partial: the stored values (via the editor's own projection) and the codebase link.
type repoSettingsSummaryVM struct {
	Panel    repoSettingsVM
	Codebase codebaseRefVM
}

func (s *Server) repoSettingsSummary(a project.Attempt) repoSettingsSummaryVM {
	return repoSettingsSummaryVM{Panel: s.repoSettingsPanel(a.Repo, ""), Codebase: s.codebaseRef(a.Repo)}
}
