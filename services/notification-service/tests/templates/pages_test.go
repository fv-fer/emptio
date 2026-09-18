package templates_test

import (
	"strings"
	"testing"

	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// pageData is what the handler passes: a brand, where the site lives, and an
// outcome. No sentence is ever handed to a page from Go.
func pageData(outcome templates.Outcome) templates.PageData {
	return templates.PageData{
		Brand:      "emptio",
		AccountURL: "https://emptio.test/account",
		Outcome:    outcome,
	}
}

// TestEveryOutcomeSaysSomething: the constants in Go and the sentences in the
// file are two halves of one contract, and the half that fails is the one a
// reader sees. An outcome with no {{define}} is an execute error, and one whose
// sentence is empty is a page that confirms nothing.
func TestEveryOutcomeSaysSomething(t *testing.T) {
	outcomes := []templates.Outcome{
		templates.OutcomeOffAlerts,
		templates.OutcomeOffAll,
		templates.OutcomeInvalid,
		templates.OutcomeExpired,
		templates.OutcomeFailed,
	}
	seen := map[string]templates.Outcome{}
	for _, o := range outcomes {
		page, err := templates.Page(templates.UnsubscribePage, pageData(o))
		if err != nil {
			t.Fatalf("outcome %q: %v", o, err)
		}
		if !strings.HasPrefix(page, "<!doctype html>") {
			t.Fatalf("outcome %q: the page does not start with a doctype:\n%.80s", o, page)
		}
		body := page[strings.Index(page, "<main>"):]
		body = body[:strings.Index(body, "</main>")]
		if strings.Contains(body, "{{") || strings.Contains(body, "<no value>") {
			t.Fatalf("outcome %q: unrendered template text:\n%s", o, body)
		}
		// The sentence is the paragraph between the heading and the account
		// line: it is the page's whole message.
		start := strings.Index(body, "<p class=")
		if start < 0 {
			start = strings.Index(body, "<p>")
		}
		if start < 0 {
			t.Fatalf("outcome %q: no message paragraph:\n%s", o, body)
		}
		rest := body[start:]
		msg := strings.TrimSpace(rest[strings.Index(rest, ">")+1 : strings.Index(rest, "</p>")])
		if len(msg) < 10 {
			t.Fatalf("outcome %q: message %q is not a sentence", o, msg)
		}
		if other, dup := seen[msg]; dup {
			t.Fatalf("outcomes %q and %q say the same thing", other, o)
		}
		seen[msg] = o
	}
}

// TestTheSuccessfulOutcomesReadAsSuccess: which outcomes are good news is the
// FILE's decision — that is why the handler passes no boolean — so the heading
// and the green sentence have to follow the outcome, not the status code.
func TestTheSuccessfulOutcomesReadAsSuccess(t *testing.T) {
	for _, o := range []templates.Outcome{templates.OutcomeOffAlerts, templates.OutcomeOffAll} {
		page, err := templates.Page(templates.UnsubscribePage, pageData(o))
		if err != nil {
			t.Fatalf("outcome %q: %v", o, err)
		}
		if !strings.Contains(page, "Obavijesti isključene") {
			t.Fatalf("outcome %q does not confirm the unsubscribe", o)
		}
		if !strings.Contains(page, `class="ok"`) {
			t.Fatalf("outcome %q does not mark its sentence as the good one", o)
		}
	}
	for _, o := range []templates.Outcome{templates.OutcomeInvalid, templates.OutcomeExpired, templates.OutcomeFailed} {
		page, err := templates.Page(templates.UnsubscribePage, pageData(o))
		if err != nil {
			t.Fatalf("outcome %q: %v", o, err)
		}
		if !strings.Contains(page, "Poveznica nije važeća") {
			t.Fatalf("outcome %q has no heading that explains itself:\n%s", o, page)
		}
		if strings.Contains(page, `class="ok"`) {
			t.Fatalf("outcome %q is painted as a success", o)
		}
	}
}

// TestThePageIsSignedAndLinksBackToTheSite: the page is served by the API, so
// every way back to the product has to be absolute — a relative "/account"
// resolves against the API's origin, where nothing answers it.
func TestThePageIsSignedAndLinksBackToTheSite(t *testing.T) {
	page, err := templates.Page(templates.UnsubscribePage, pageData(templates.OutcomeOffAlerts))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	for _, want := range []string{
		"— emptio",
		`href="https://emptio.test/account"`,
		"prefers-color-scheme: dark",
		`<html lang="hr">`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the page is missing %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `href="/account"`) {
		t.Fatal("the account link is relative: it will resolve against the API's origin")
	}
}

// TestAnUnknownPageIsAnError, rather than an empty 200.
func TestAnUnknownPageIsAnError(t *testing.T) {
	if _, err := templates.Page("nema-ove-stranice", pageData(templates.OutcomeOffAll)); err == nil {
		t.Fatal("a page that does not exist rendered without an error")
	}
	if templates.HasPage("nema-ove-stranice") {
		t.Fatal("HasPage said yes to a page that does not exist")
	}
	if !templates.HasPage(templates.UnsubscribePage) {
		t.Fatal("HasPage said no to the unsubscribe page")
	}
}

// TestAPageIsNotALetter: the two halves of the package share an embedded
// filesystem, so this is the line that keeps them separate. "pages" is a
// directory with no body.txt, and Has — "can I send this as a letter?" — must
// stay false for it, or InternalNotify would accept `template: "pages"`.
func TestAPageIsNotALetter(t *testing.T) {
	if templates.Has(templates.Purpose("pages")) {
		t.Fatal(`Has("pages") is true: a page can be sent as a letter`)
	}
}

// TestTheFilesOutcomeListMatchesTheConstants: Outcomes reads the names the page
// itself compares against, which is what makes drift visible from a test rather
// than from a reader.
//
// Every name the file mentions must be a constant that exists — a typo in the
// file ("off-alert") would otherwise render the fallback sentence to somebody
// whose alerts really were turned off. And the two outcomes that read as GOOD
// news must be named explicitly: the chain's last branch is the "this went
// wrong" sentence, and the one thing a success may never do is fall through to
// it.
func TestTheFilesOutcomeListMatchesTheConstants(t *testing.T) {
	got, err := templates.Outcomes(templates.UnsubscribePage)
	if err != nil {
		t.Fatalf("outcomes: %v", err)
	}
	known := map[string]bool{
		string(templates.OutcomeOffAlerts): true,
		string(templates.OutcomeOffAll):    true,
		string(templates.OutcomeInvalid):   true,
		string(templates.OutcomeExpired):   true,
		string(templates.OutcomeFailed):    true,
	}
	named := map[string]bool{}
	for _, name := range got {
		if !known[name] {
			t.Fatalf("the page branches on %q, which is not an outcome constant (it names %v)", name, got)
		}
		named[name] = true
	}
	for _, must := range []templates.Outcome{templates.OutcomeOffAlerts, templates.OutcomeOffAll} {
		if !named[string(must)] {
			t.Fatalf("the page has no branch for %q: it would answer with the failure sentence", must)
		}
	}
}
