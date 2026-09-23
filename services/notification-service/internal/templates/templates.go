// Package templates holds every letter the platform sends: one directory per
// purpose, and all of their text. The files decide what a letter says — see
// docs/flows/notifications.md.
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

// The embedded letters and pages, whole directories at a time. The pattern is */*.txt
// rather than the file names because go:embed refuses a pattern that matches nothing —
// an optional file has to be matched, not required. pages/*.html is named as well: a
// page is SERVED and a letter is SENT (see pages.go).
//
//go:embed layout.html */*.txt */*.html pages/*.html
var files embed.FS

// Purpose names a letter, and is also the name of its directory. The directory IS
// the list: a purpose with no files fails at Render with the name it looked for.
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
	// another request on the same listing was accepted.
	ReservationDeclined Purpose = "reservation_declined"
	// ListingAvailable tells every SAVER that a hold has ended: the one letter
	// in the product that a person asked for by pressing a heart.
	ListingAvailable Purpose = "listing_available"
	// VerifyPhone carries the 6-digit code that proves a phone number: an SMS,
	// so no subject, no HTML, and ASCII only. One Croatian diacritic switches
	// the whole message from GSM-7 to UCS-2 and doubles the bill.
	VerifyPhone Purpose = "verify_phone"
)

// Data is everything any letter can say. One struct rather than a map, so a
// template asking for a field nobody fills is visible in review rather than an
// empty sentence; a letter ignores what it does not use.
type Data struct {
	// Name is the recipient's name as they typed it at signup.
	Name string
	// Brand is the product's name, used for the signature and the wordmark.
	Brand string
	// Link is the absolute URL the letter asks the reader to open; empty for a letter
	// with no link, which is why no letter gets a button it did not write itself.
	Link string
	// Email is the address being confirmed (the NEW one, for a change).
	Email string
	// Provider is how a passwordless account signs in ("Google", "Facebook").
	Provider string
	// Code is the phone-verification code. It goes in an SMS and nowhere else, and it
	// is never logged: the log records that a code was sent, not what it was.
	Code string
	// Subject is filled in BY THE RENDERER, from the subject template, before the HTML
	// is built — so the document's <title> can say the same thing as the inbox line.
	Subject string

	// SubjectName is the OTHER party in a letter about two people ("Ana traži
	// rezervaciju"). The producer knows an id, not a name; empty when the directory
	// could not resolve one, which is why every sentence using it survives that.
	SubjectName string
	// Listing is the card a letter is about: one field rather than four,
	// because every letter that shows a listing shows all of them.
	Listing Listing
	// Days is how long a hold was asked for, in the reservation letters.
	Days int
	// Until is when a hold ends, already formatted by the producer: the letters are
	// text files, and a date is a sentence in them.
	Until string
	// SubjectUserID is the OTHER party's account id as the producer knows it, never
	// rendered — the service resolves it into SubjectName (see resolveRequest).
	SubjectUserID string

	// SearchName is a saved search's own name ("Bicikli · Zagreb · do 300 €").
	SearchName string
	// SearchURL opens the search with its filters, for "vidi sve".
	SearchURL string
	// Listings are the new matches in the window, already capped by the producer.
	Listings []Listing
	// Total is how many matched in the window, which may exceed len(Listings).
	Total int
	// UnsubscribeLink stops the alerts without a sign-in. Required by Gmail and Yahoo
	// of bulk senders, and the only honest way out of a letter nobody asked for
	// one-by-one.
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
// everything it reads. It sits next to the embed pattern on purpose: renaming the
// file breaks that line's embed first, so the two cannot drift apart silently.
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
	// newListings pluralises the way Croatian does: "1 novih oglasa" in a
	// subject line is what makes a letter look automated.
	"newListings": NewListings,
}

// NewListings renders a count with the right Croatian form: 1 novi oglas,
// 2–4 nova oglasa, 5+ novih oglasa, with the teens (11–14) taking the last form.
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
		// newline, and one left in would be Q-encoded to keep the header legal
		// (see internal/mail), turning a plain ASCII subject into "=?utf-8?q?…".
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
// tells "a letter I can send" from a name somebody made up.
func Has(p Purpose) bool {
	_, err := load(p)
	return err == nil
}

// FromMap builds Data from a notifications.requested payload, whose data field is a
// map<string,string> so a new letter needs no schema change. An unknown key is ignored
// rather than an error: the map is the extension point. A caller that needs more than
// strings (the search alert's listings) builds Data directly.
func FromMap(m map[string]string) Data {
	return Data{
		Name:     m["name"],
		Brand:    m["brand"],
		Link:     m["link"],
		Email:    m["email"],
		Provider: m["provider"],
		Code:     m["code"],
		// The reservation letters' own fields.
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
// returning 0 when it is absent or unreadable: the map is map<string,string> to
// keep a new letter from needing a schema change, so a count arrives as text.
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

// load parses a purpose once and keeps it: a letter is sent by a consumer that may be
// handling a burst, and the parse is pure waste after the first one. Each template is
// created under its FILE's base name, because ParseFS replaces a template of the same
// name and any other name leaves the receiver empty.
//
// body.txt is required, the rest optional (docs/flows/notifications.md).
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
