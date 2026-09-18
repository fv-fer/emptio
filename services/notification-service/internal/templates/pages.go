// Pages: the HTML this service SERVES, as opposed to the letters it sends.
//
// The distinction is the reason for the second half of this package. A letter is
// addressed to somebody, travels down a channel and is built into layout.html —
// the e-mail shell with its tables and inline styles. A page is an HTTP response
// to a click: it has a status code, it is read by a browser rather than an inbox,
// and the mail shell is exactly the wrong container for it (a browser strips
// nothing and a <style> block is the right tool, while an inbox strips it).
//
// What the two share is the rule that matters: THE FILES DECIDE WHAT IS SAID,
// and the code decides only which one to say. The handler passes an outcome —
// "expired", "off-all" — and never a sentence, because copy in Go is how a page
// drifts away from the letters it belongs with, and how it ends up without the
// dark theme they were given.
package templates

import (
	"bytes"
	"fmt"
	htmltemplate "html/template"
	"regexp"
	"sort"
	"sync"
)

// The pages share the letters' embedded filesystem (see the pattern in
// templates.go, which names pages/*.html explicitly): one embed declaration for
// everything this package renders keeps "what ships in the binary" in one place.

// PageName names one of the service's pages, and is also the base name of its
// file under pages/. As with Purpose, there is no enum of these in Go: the
// directory IS the list, and a name with no file fails at Page with the name it
// looked for.
type PageName string

// UnsubscribePage is the page the one-click unsubscribe link lands on. The link
// is followed from an inbox, so the page is public and the signed token in its
// query string is the whole credential.
const UnsubscribePage PageName = "unsubscribe"

// Outcome is which state of a page to render: the part the code knows (it is the
// one holding the HTTP status) and the file turns into words. These are the
// strings pages/unsubscribe.html branches on, and a test renders every one of
// them — and checks that no two of them say the same thing — so a constant with
// no branch of its own cannot quietly reach a reader as "something went wrong".
type Outcome string

const (
	// OutcomeOffAlerts: a saved search's alerts are off — what the link in an
	// alert letter promises.
	OutcomeOffAlerts Outcome = "off-alerts"
	// OutcomeOffAll: the letters are off wholesale (a preference, not one
	// search), which is what a link from another kind answers.
	OutcomeOffAll Outcome = "off-all"
	// OutcomeExpired: the token is malformed, unknown or already used. One
	// answer for all three on purpose — the reader can act on none of the
	// differences, and a page that explains them one by one is a page that
	// tells a stranger whether a token they invented ever existed.
	OutcomeExpired Outcome = "expired"
	// OutcomeInvalid: no token at all — a truncated link, usually by a mail
	// client that wrapped it.
	OutcomeInvalid Outcome = "invalid"
	// OutcomeFailed: the service could not answer. The reader is told to try
	// again rather than shown a stack trace.
	OutcomeFailed Outcome = "failed"
)

// PageData is everything a page can say. Deliberately not Data: a page has no
// subject, no text part and no push line, and a shared struct would let a page
// ask for fields that only a letter has.
type PageData struct {
	// Brand is the product name, as the pages are signed with.
	Brand string
	// AccountURL is the ABSOLUTE address of the site's account page. Absolute
	// because the page is served by the API: "/account" would resolve against
	// the API's origin, where there is no such route, and 404 for somebody who
	// only wanted to turn alerts back on.
	AccountURL string
	// Outcome is which state to render.
	Outcome Outcome
}

var (
	pagesMu    sync.Mutex
	pageCache  = map[PageName]*htmltemplate.Template{}
	pagesParse = func(name PageName) (*htmltemplate.Template, error) {
		file := "pages/" + string(name) + ".html"
		if _, err := files.Open(file); err != nil {
			return nil, fmt.Errorf("templates: page %s: %w", name, err)
		}
		// Created under its FILE's base name, the same rule the letters follow:
		// ParseFS replaces a template of the same name, so naming it anything
		// else leaves the receiver pointing at an empty template.
		return htmltemplate.New(string(name)+".html").ParseFS(files, file)
	}
)

// Page renders one of the service's pages to HTML. A missing file — or an
// outcome the page has no sentence for — is an error rather than a blank page: a
// reader who clicked "unsubscribe" and got nothing cannot tell whether their
// alerts stopped.
func Page(name PageName, data PageData) (string, error) {
	p, err := loadPage(name)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := p.ExecuteTemplate(&buf, string(name)+".html", data); err != nil {
		return "", fmt.Errorf("templates: page %s: %w", name, err)
	}
	return buf.String(), nil
}

// HasPage reports whether a page exists on disk, which is how a caller tells a
// page it can serve from a route it made up.
func HasPage(name PageName) bool {
	_, err := loadPage(name)
	return err == nil
}

// Outcomes lists the outcomes a page names, read out of the file itself: the
// strings its {{if eq .Outcome "…"}} chain compares against. It exists so a test
// can fail when a constant above has no branch in the file — the drift that would
// silently answer "something went wrong" to somebody whose alerts were in fact
// turned off.
//
// A regex over our own embedded file rather than a walk of the parse tree: the
// question is textual ("which names does this file mention?"), and the AST walk
// that answers it is twenty lines of node types for a five-line answer.
func Outcomes(name PageName) ([]string, error) {
	raw, err := files.ReadFile("pages/" + string(name) + ".html")
	if err != nil {
		return nil, fmt.Errorf("templates: page %s: %w", name, err)
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range outcomeRef.FindAllStringSubmatch(string(raw), -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out, nil
}

// outcomeRef matches the comparisons in a page's outcome chain.
var outcomeRef = regexp.MustCompile(`eq \.Outcome "([a-z-]+)"`)

// loadPage parses a page once and keeps it: a page is served on every click of a
// link that sits in thousands of inboxes, and the parse is pure waste after the
// first one.
func loadPage(name PageName) (*htmltemplate.Template, error) {
	pagesMu.Lock()
	defer pagesMu.Unlock()
	if p, ok := pageCache[name]; ok {
		return p, nil
	}
	p, err := pagesParse(name)
	if err != nil {
		return nil, err
	}
	pageCache[name] = p
	return p, nil
}
