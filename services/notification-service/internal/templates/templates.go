// Package templates holds every letter the platform sends: one directory per
// purpose, and all of their text.
//
// The copy is FILES rather than Go string literals because it is the part of a
// letter that changes — a wording fix, a new sentence about a deadline, a
// translation — and none of that should mean editing a fmt.Sprintf with six
// arguments and hoping the placeholders still line up. The code in the sibling
// packages decides WHO gets a letter and WHAT link it carries; these files decide
// what it says.
//
//	internal/templates/
//	├── templates.go      this file: load, fill, escape
//	├── layout.html       the shell every HTML letter is built into
//	├── verify_email/     subject.txt · body.txt · body.html
//	├── reset_password/   …
//	├── change_email/     …
//	├── wrong_provider/   …
//	├── search_alert/     …
//	├── reservation_requested/  …
//	├── reservation_accepted/   …
//	├── reservation_declined/   …
//	├── listing_available/      …
//	└── verify_phone/     body.txt only — an SMS is one short line
//
// A purpose provides what its channel needs: body.txt is required, because
// every message has text; subject.txt is an inbox line and body.html is the
// rich half, so a purpose that has neither needs no stand-in file.
//
// Rendering is html/template, so escaping is contextual and automatic: a name
// containing "<" cannot break the markup, and a link inside an href is escaped
// as a URL rather than as text. The plain-text half is text/template, which
// escapes nothing — correctly, because there is nothing to escape in a text part.
package templates

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"strconv"
	"strings"
	"sync"
	texttemplate "text/template"
)

// The embedded letters and pages. Every purpose directory is embedded whole, so
// adding a file to one is enough for it to be compiled into the binary. push.txt
// is the only optional file: a letter that reads well in a notification drawer
// writes one, and the rest fall back to their first line. (The pattern is
// */*.txt rather than naming the three files, because go:embed refuses a pattern
// that matches nothing — an optional file has to be matched, not required.)
//
// pages/*.html is named as well even though */*.html already matches it, because
// the two halves of this package are separate contracts: a page is SERVED, a
// letter is SENT (see pages.go), and a page must not stop shipping because the
// letters' glob was narrowed.
//
//go:embed layout.html */*.txt */*.html pages/*.html
var files embed.FS

// Purpose names a letter, and is also the name of its directory. There is no
// enum of these in Go on purpose: the directory IS the list, and a purpose that
// does not exist fails at Render with the name it looked for.
type Purpose string

const (
	// VerifyEmail asks a new account to confirm its address.
	VerifyEmail Purpose = "verify_email"
	// ResetPassword carries the one link that can set a new password.
	ResetPassword Purpose = "reset_password"
	// ChangeEmail confirms a NEW address, and goes to that new address.
	ChangeEmail Purpose = "change_email"
	// WrongProvider explains a reset request for a passwordless account.
	WrongProvider Purpose = "wrong_provider"
	// SearchAlert reports new listings that match a saved search.
	SearchAlert Purpose = "search_alert"
	// ReservationRequested tells a seller that somebody wants their listing
	// held, for how long, and where to answer.
	ReservationRequested Purpose = "reservation_requested"
	// ReservationAccepted tells the buyer the hold is theirs, until when, and
	// that the rest is between them and the seller.
	ReservationAccepted Purpose = "reservation_accepted"
	// ReservationDeclined is the "no" — the seller's, or the automatic one when
	// another request on the same listing was accepted. Both are the same
	// sentence to the person reading it.
	ReservationDeclined Purpose = "reservation_declined"
	// ListingAvailable tells every SAVER that a hold has ended and the listing
	// is free again. It is the one letter in the product that a person asked
	// for by pressing a heart.
	ListingAvailable Purpose = "listing_available"
	// VerifyPhone carries the 6-digit code that proves a phone number. It is
	// an SMS, so it has no subject and no HTML: one line, and deliberately
	// without diacritics — a single č or ć switches the whole message from
	// GSM-7 (160 characters per segment) to UCS-2 (70), which costs more and
	// arrives as two messages.
	VerifyPhone Purpose = "verify_phone"
)

// Data is everything any letter can say. One struct rather than a map, so a
// template that asks for a field nobody fills is a compile-time-ish mistake in
// review rather than an empty sentence; a letter simply ignores what it does not
// use.
type Data struct {
	// Name is the recipient's name as they typed it at signup.
	Name string
	// Brand is the product's name ("emptio" until the rebrand lands), used for
	// the signature and the wordmark.
	Brand string
	// Link is the absolute URL the letter asks the reader to open. Empty for a
	// letter that carries no link, which is why no letter gets a button it did
	// not write itself.
	Link string
	// Email is the address being confirmed (the NEW one, for a change).
	Email string
	// Provider is how a passwordless account signs in ("Google", "Facebook").
	Provider string
	// Code is the phone-verification code. It goes in an SMS and nowhere else,
	// and it is never logged: the delivery log records that the code was sent,
	// not what it was.
	Code string
	// Subject is filled in BY THE RENDERER, from the subject template, before
	// the HTML is built — so the document's <title> can say the same thing as
	// the inbox line without every caller passing it twice.
	Subject string

	// SubjectName is the OTHER party in a letter about two people ("Ana traži
	// rezervaciju"): the producer knows the person's id and not their name, and
	// the notification service fills this from its address book, exactly as it
	// fills the recipient's Name. Empty when it could not be resolved, which is
	// why every sentence that uses it is phrased to survive that ("Kupac traži
	// rezervaciju") — printing an id at somebody is not an option.
	SubjectName string
	// Listing is the card a letter is about: the title, the price, the photo
	// and the location. One field rather than four, because every letter that
	// shows a listing shows all of them.
	Listing Listing
	// Days is how long a hold was asked for, in the reservation letters.
	Days int
	// Until is when a hold ends, already formatted by the producer (the letters
	// are text files, and a date is a sentence in them — not a number to
	// format in three places).
	Until string
	// SubjectUserID is the OTHER party's account id as the producer knows it.
	// It is never rendered: the service resolves it into SubjectName (see
	// resolveRequest) and a letter that cannot resolve one uses a neutral
	// sentence instead of printing this.
	SubjectUserID string

	// SearchName is a saved search's own name ("Bicikli · Zagreb · do 300 €").
	SearchName string
	// SearchURL opens the search with its filters, for "vidi sve".
	SearchURL string
	// Listings are the new matches in the window, already capped by the
	// producer (six at most).
	Listings []Listing
	// Total is how many matched in the window, which may exceed len(Listings).
	Total int
	// UnsubscribeLink stops the alerts without a sign-in. Required by Gmail and
	// Yahoo for bulk senders, and the only honest way out of a letter nobody
	// asked for one-by-one.
	UnsubscribeLink string
}

// Listing is one card in an alert letter: the same four facts the search row
// shows, and nothing else — a letter is not a page.
type Listing struct {
	ID           string
	Title        string
	PriceCents   int64
	ImageURL     string
	LocationName string
	// URL is the listing's absolute address, built by the producer.
	URL string
}

// Letter is one rendered letter, ready for the transport.
type Letter struct {
	Subject string
	Text    string
	HTML    string
	// Push is the notification-drawer line: the letter's own push.txt when it
	// has one, otherwise its first line. A drawer is not a letterbox, so the
	// letters that matter on a phone say what they mean in one line.
	Push string
}

// The layout's template NAME is its file's base name, which is how ParseFS names
// everything it reads. It is a constant next to the embed pattern above on
// purpose: renaming the file breaks this line's embed first, so the two cannot
// drift apart silently.
const layoutName = "layout.html"

// set is one purpose's parsed templates: the plain-text body (the only required
// one), and the optional subject, HTML shell with its content, and push line.
type set struct {
	subject *texttemplate.Template
	text    *texttemplate.Template
	page    *htmltemplate.Template
	push    *texttemplate.Template
}

var (
	mu    sync.Mutex
	cache = map[Purpose]*set{}
)

// funcs are the helpers the letters may use.
var funcs = map[string]any{
	// price formats cents the way the site does, in the Croatian convention
	// (1.234,56 €). Zero is "Dogovor" — a classified with no price is a
	// negotiation, and "0,00 €" in an inbox reads like a bug.
	"price": FormatPrice,
	// newListings pluralises "new listing" the way Croatian does (1 novi
	// oglas, 2 nova oglasa, 5 novih oglasa): "1 novih oglasa" in a subject line
	// is exactly the kind of thing that makes a letter look automated.
	"newListings": NewListings,
}

// NewListings renders a count with the right Croatian form: 1 novi oglas,
// 2–4 nova oglasa, 5+ novih oglasa — with the teens (11–14) taking the last
// form, as Croatian requires.
func NewListings(n int) string {
	word := "novih oglasa"
	switch {
	case n == 1:
		word = "novi oglas"
	case n%100 < 11 || n%100 > 14:
		switch n % 10 {
		case 2, 3, 4:
			word = "nova oglasa"
		}
	}
	return strconv.Itoa(n) + " " + word
}

// Render fills the letter for one purpose. A missing template file or an
// unknown purpose is an error, never an empty letter: a person waiting for a
// verification link is the last reader who should receive a blank page.
func Render(p Purpose, data Data) (Letter, error) {
	s, err := load(p)
	if err != nil {
		return Letter{}, err
	}
	var subject, text, page bytes.Buffer
	if s.subject != nil {
		if err := s.subject.Execute(&subject, data); err != nil {
			return Letter{}, fmt.Errorf("templates: %s subject: %w", p, err)
		}
		// Trimmed, because a subject IS one header line: the file ends with a
		// newline, and a trailing one would travel inside the header — it would
		// be Q-encoded to keep it legal (see pkg/mail), turning a plain ASCII
		// subject into "=?utf-8?q?…" in every inbox.
		data.Subject = strings.TrimSpace(subject.String())
	}
	if err := s.text.Execute(&text, data); err != nil {
		return Letter{}, fmt.Errorf("templates: %s text: %w", p, err)
	}
	if s.page != nil {
		if err := s.page.ExecuteTemplate(&page, layoutName, data); err != nil {
			return Letter{}, fmt.Errorf("templates: %s html: %w", p, err)
		}
	}
	push := firstLine(text.String())
	if s.push != nil {
		var buf bytes.Buffer
		if err := s.push.Execute(&buf, data); err != nil {
			return Letter{}, fmt.Errorf("templates: %s push: %w", p, err)
		}
		if line := strings.TrimSpace(buf.String()); line != "" {
			push = line
		}
	}
	return Letter{Subject: data.Subject, Text: text.String(), HTML: page.String(), Push: push}, nil
}

// firstLine is the fallback push body: the first line of the text part that
// says something (a greeting followed by a blank line is not a body).
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "--") {
			return line
		}
	}
	return ""
}

// Has reports whether a purpose has templates on disk, which is how the service
// tells "a letter I can send" from "a template name somebody made up" without
// rendering it first.
func Has(p Purpose) bool {
	_, err := load(p)
	return err == nil
}

// FromMap builds Data from a notifications.requested payload, whose data field
// is a map<string,string> so that a new letter does not need a schema change.
//
// The four auth letters' fields are named here; a caller that needs more than
// strings (the search alert's list of listings) builds Data directly instead of
// encoding a list into a map. An unknown key is ignored rather than an error:
// the map is the extension point, and a producer that adds a key this version
// does not know is not wrong.
func FromMap(m map[string]string) Data {
	return Data{
		Name:     m["name"],
		Brand:    m["brand"],
		Link:     m["link"],
		Email:    m["email"],
		Provider: m["provider"],
		Code:     m["code"],
		// The reservation letters' own fields. `subject_user_id` is not here:
		// it is an ID, and the service resolves it into SubjectName before the
		// letter is rendered (see service.resolveSubjectName) — the whole point
		// being that no letter ever prints an id.
		SubjectName: m["subject_name"],
		Listing: Listing{
			Title:        m["listing_title"],
			PriceCents:   parseInt64(m["price_cents"]),
			ImageURL:     m["image_url"],
			LocationName: m["location_name"],
			URL:          m["listing_url"],
		},
		Days:  int(parseInt64(m["days"])),
		Until: m["until"],
		// SubjectUserID is an ID and stays one: the service resolves it into
		// SubjectName before rendering, because no letter prints an id.
		SubjectUserID: m["subject_user_id"],
	}
}

// parseInt64 reads a producer-supplied number out of the letter's string map,
// returning 0 when it is absent or unreadable. The letters' data map is
// map<string,string> (that is what keeps a new letter from needing a schema
// change), so a count arrives as text.
func parseInt64(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// FormatPrice renders cents as Croatian currency: "1.234,56 €", whole euros
// without decimals ("300 €"), and zero as "Dogovor".
func FormatPrice(cents int64) string {
	if cents <= 0 {
		return "Dogovor"
	}
	whole := strconv.FormatInt(cents/100, 10)
	grouped := group(whole)
	if cents%100 == 0 {
		return grouped + " €"
	}
	dec := strconv.FormatInt(cents%100, 10)
	if len(dec) == 1 {
		dec = "0" + dec
	}
	return grouped + "," + dec + " €"
}

// group inserts thousands separators ('.') the Croatian way.
func group(digits string) string {
	n := len(digits)
	if n <= 3 {
		return digits
	}
	var b strings.Builder
	pre := n % 3
	if pre > 0 {
		b.WriteString(digits[:pre])
	}
	for i := pre; i < n; i += 3 {
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

// load parses a purpose once and keeps it. Parsing per letter would also work
// (these are a handful of small files), but a letter is sent by a consumer that
// may be handling a burst, and the parse is pure waste after the first one.
//
// Each template is created under its FILE's base name on purpose: ParseFS
// replaces a template of the same name, so naming it anything else would leave
// the receiver pointing at an empty template while the parsed one sits in the
// namespace unused — an error that only shows up at send time.
//
// body.txt is required and the other two are not: a message with no text is not
// a message, while an SMS legitimately has neither an inbox line nor a rich
// half. A purpose that DOES need them is covered by a test over the e-mail
// purposes, which is where the strictness belongs — this loader cannot tell
// which channel a purpose is for, and should not guess.
func load(p Purpose) (*set, error) {
	mu.Lock()
	defer mu.Unlock()
	if s, ok := cache[p]; ok {
		return s, nil
	}
	dir := string(p)
	if _, err := files.Open(dir + "/body.txt"); err != nil {
		return nil, fmt.Errorf("templates: %s: %w", p, err)
	}
	text, err := texttemplate.New("body.txt").Funcs(funcs).ParseFS(files, dir+"/body.txt")
	if err != nil {
		return nil, fmt.Errorf("templates: %s: %w", p, err)
	}
	s := &set{text: text}
	if _, err := files.Open(dir + "/subject.txt"); err == nil {
		subject, err := texttemplate.New("subject.txt").Funcs(funcs).ParseFS(files, dir+"/subject.txt")
		if err != nil {
			return nil, fmt.Errorf("templates: %s: %w", p, err)
		}
		s.subject = subject
	}
	// The layout is parsed with the body, which defines "content" and may
	// override "preheader" — the hidden line an inbox shows next to the subject.
	if _, err := files.Open(dir + "/body.html"); err == nil {
		page, err := htmltemplate.New(layoutName).Funcs(funcs).ParseFS(files, layoutName, dir+"/body.html")
		if err != nil {
			return nil, fmt.Errorf("templates: %s: %w", p, err)
		}
		s.page = page
	}
	// push.txt is optional: a purpose without one still delivers, using its
	// first line as the notification body.
	if _, err := files.Open(dir + "/push.txt"); err == nil {
		push, err := texttemplate.New("push.txt").Funcs(funcs).ParseFS(files, dir+"/push.txt")
		if err != nil {
			return nil, fmt.Errorf("templates: %s push: %w", p, err)
		}
		s.push = push
	}
	cache[p] = s
	return s, nil
}
