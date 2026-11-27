package acceptance

import (
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/event"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/ticketlog"
)

// drvweb-034: investigations (drv-071) on the attempts dashboard, with Tickets /
// Investigations filter chips. The fixture is a real internal/web server over a
// data root holding three ordinary tickets (Running, Review, Stuck) and two
// investigations of cb-acme made by investigation.Create (@1 Running, @2 with an
// open escalation, so Stuck).

func init() {
	for text, fn := range map[string]StepFunc{
		"a dashboard with ordinary tickets and two investigations of a codebase": d34GivenBoard,
		"the default dashboard shows both kinds with both chips on":              d34ThenMixed,
		"each investigation card is marked and addressed codebase-id at n":       d34ThenMarked,
		"I switch the Tickets chip off":                                          d34WhenChipOff("tickets"),
		"I switch the Investigations chip off":                                   d34WhenChipOff("investigations"),
		"the dashboard shows only investigations with counts to match":           d34ThenOnly("investigations"),
		"the dashboard shows only tickets with counts to match":                  d34ThenOnly("tickets"),
		"the escalated investigation is in the Stuck column":                     d34ThenStuck,
	} {
		if _, clash := registry[text]; clash {
			panic("duplicate acceptance step registration: " + text)
		}
		registry[text] = fn
	}
}

const d34CB = "cb-acme"

var d34TicketCards = []string{"ORD-1-0001", "ORD-2-0001", "ORD-3-0001"}
var d34InvCards = []string{d34CB + "-0001", d34CB + "-0002"}

func d34GivenBoard(w *World, sr *StepRun) error {
	b, err := seedLedgerBoard(w, func(root store.Root, repo string) error {
		for _, t := range []string{"ORD-1", "ORD-2", "ORD-3"} {
			if err := addTypedTicket(root, repo, t, ""); err != nil {
				return err
			}
		}
		if err := cbAppend(root, "ORD-2", event.Event{Type: "review", Body: "done, please review"}); err != nil {
			return err
		}
		if err := cbAppend(root, "ORD-3", event.Event{Type: "escalation", Body: "which base image?"}); err != nil {
			return err
		}
		cb := codebase.Codebase{ID: d34CB, Path: repo}
		for _, title := range []string{"Where do agents get stuck?", "Why do reviews bounce?"} {
			if _, err := investigation.Create(root, investigation.New{Codebase: cb, Title: title, Actor: "human:acceptance"}); err != nil {
				return err
			}
		}
		_, err := ticketlog.Append(root, d34CB, "0002", event.Event{Type: "escalation", Actor: "agent:acceptance",
			Body: "Two proposals conflict: tighten the spec template, or add a repo ledger fact?"})
		return err
	})
	if err != nil {
		return err
	}
	w.set("board", b)
	return nil
}

// d34Counts checks the column header counts on a board page.
func d34Counts(body string, running, stuck, review int) error {
	for col, n := range map[string]int{"running": running, "stuck": stuck, "review": review} {
		if want := fmt.Sprintf(`data-testid="count-%s">%d<`, col, n); !strings.Contains(body, want) {
			return fmt.Errorf("the %s column header does not count %d", col, n)
		}
	}
	return nil
}

func d34Has(body string, cards []string, want bool) error {
	for _, c := range cards {
		if got := strings.Contains(body, `data-testid="card-`+c+`"`); got != want {
			return fmt.Errorf("card %s present=%v, want %v", c, got, want)
		}
	}
	return nil
}

func d34ThenMixed(w *World, sr *StepRun) error {
	body, err := getHTML(w, "/")
	if err != nil {
		return err
	}
	if err := d34Has(body, append(append([]string{}, d34TicketCards...), d34InvCards...), true); err != nil {
		return err
	}
	for _, k := range []string{"tickets", "investigations"} {
		if !strings.Contains(body, `data-testid="kind-chip-`+k+`" data-on="true"`) {
			return fmt.Errorf("the %s chip is not on by default", k)
		}
	}
	if !strings.Contains(body, `data-testid="count-kind-tickets">3<`) || !strings.Contains(body, `data-testid="count-kind-investigations">2<`) {
		return fmt.Errorf("the chips do not count 3 tickets and 2 investigations")
	}
	if err := d34Counts(body, 2, 2, 1); err != nil {
		return err
	}
	return shoot(w, sr, "/", "drvweb-034-mixed-dashboard", true, `[data-testid="kind-chips"]`, "")
}

func d34ThenMarked(w *World, sr *StepRun) error {
	body, err := getHTML(w, "/")
	if err != nil {
		return err
	}
	for i, c := range d34InvCards {
		n := i + 1
		for _, want := range []string{
			`data-testid="investigation-badge-` + c + `"`,
			fmt.Sprintf(`data-testid="inv-addr-%s">%s@%d<`, c, d34CB, n),
			fmt.Sprintf(`href="/ticket/%s/%04d`, d34CB, n),
		} {
			if !strings.Contains(body, want) {
				return fmt.Errorf("investigation card %s lacks %s", c, want)
			}
		}
	}
	if strings.Contains(body, `data-testid="investigation-badge-ORD-1-0001"`) {
		return fmt.Errorf("an ordinary ticket is marked an investigation")
	}
	attachText(sr, "drvweb-034-investigation-cards",
		"cb-acme@1 and cb-acme@2 carry the investigation badge, their <codebase-id>@<n> address, their framing as the title, and link to the attempt view (no investigation page yet)")
	return nil
}

var d34HrefRe = regexp.MustCompile(`<a class="kind-chip[^"]*" href="([^"]+)"\s+data-testid="kind-chip-([a-z]+)"`)

// d34WhenChipOff follows the chip's own href from the default dashboard, as a
// click would, and records the resulting page path.
func d34WhenChipOff(kind string) StepFunc {
	return func(w *World, sr *StepRun) error {
		body, err := getHTML(w, "/")
		if err != nil {
			return err
		}
		for _, m := range d34HrefRe.FindAllStringSubmatch(body, -1) {
			if m[2] == kind {
				w.set("d34path", html.UnescapeString(m[1]))
				return nil
			}
		}
		return fmt.Errorf("no clickable %s chip on the default dashboard", kind)
	}
}

func d34ThenOnly(kind string) StepFunc {
	return func(w *World, sr *StepRun) error {
		path, _ := w.get("d34path").(string)
		if path == "" {
			return fmt.Errorf("no chip was switched off")
		}
		if want := "kind=" + kind; !strings.Contains(path, want) {
			return fmt.Errorf("the chip led to %s, want a URL carrying %s", path, want)
		}
		body, err := getHTML(w, path)
		if err != nil {
			return err
		}
		shown, hidden, other := d34InvCards, d34TicketCards, "tickets"
		running, stuck, review := 1, 1, 0
		if kind == "tickets" {
			shown, hidden, other = d34TicketCards, d34InvCards, "investigations"
			review = 1
		}
		if err := d34Has(body, shown, true); err != nil {
			return err
		}
		if err := d34Has(body, hidden, false); err != nil {
			return err
		}
		if err := d34Counts(body, running, stuck, review); err != nil {
			return err
		}
		if !strings.Contains(body, `data-testid="kind-chip-`+other+`" data-on="false"`) {
			return fmt.Errorf("the %s chip is not shown off", other)
		}
		// The 3s poll keeps the filter, so the refresh never drops back to both kinds.
		if !strings.Contains(body, `hx-get="/board?kind=`+kind+`&amp;view=code"`) {
			return fmt.Errorf("the board poll URL does not carry kind=%s", kind)
		}
		return shoot(w, sr, path, "drvweb-034-"+kind+"-only", true, `[data-testid="kind-chips"]`, "")
	}
}

func d34ThenStuck(w *World, sr *StepRun) error {
	body, err := getHTML(w, "/board?view=code&kind=investigations")
	if err != nil {
		return err
	}
	i := strings.Index(body, `data-testid="col-stuck"`)
	j := strings.Index(body, `data-testid="col-review"`)
	if i < 0 || j < i {
		return fmt.Errorf("no Stuck column on the board")
	}
	if !strings.Contains(body[i:j], `data-testid="card-`+d34CB+`-0002"`) {
		return fmt.Errorf("the escalated investigation %s@2 is not in the Stuck column", d34CB)
	}
	if strings.Contains(body[i:j], `data-testid="card-`+d34CB+`-0001"`) {
		return fmt.Errorf("the running investigation %s@1 is in the Stuck column", d34CB)
	}
	return shoot(w, sr, "/", "drvweb-034-investigation-needs-me", true, `[data-testid="card-`+d34CB+`-0002"]`, "")
}
