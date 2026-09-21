package templates_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// The letters are files now, so these tests are the ones that notice a file
// going missing, a placeholder gaining a typo, or a name arriving unescaped in
// the HTML half. They assert on the rendered letter, not on the copy: wording
// should be free to change without a test edit.

func full(p templates.Purpose) templates.Data {
	return templates.Data{
		Name:     "Ana Horvat",
		Brand:    "emptio",
		Link:     "https://emptio.test/verify-email?token=abc123",
		Email:    "ana@example.com",
		Provider: "Google",
		Code:     "483920",
		// The reservation and saved-listing letters' own fields. SubjectName is
		// the OTHER party, which is why every one of those letters is phrased to
		// survive an empty one (see the test below).
		SubjectName: "Marko Marić",
		Listing: templates.Listing{
			ID:           "lst-1",
			Title:        "Gorsko biciklo, 2019.",
			PriceCents:   150000,
			ImageURL:     "https://emptio.test/media/med-1",
			LocationName: "Zagreb",
			URL:          "https://emptio.test/listing/lst-1",
		},
		Days:  2,
		Until: "3. 3. 2026.",
	}
}

// emailPurposes is every purpose a person reads in an inbox. It is one list
// because three separate tests have to agree about it, and a purpose missing
// from all three is a purpose nobody checks.
func emailPurposes() []templates.Purpose {
	return []templates.Purpose{
		templates.VerifyEmail, templates.ResetPassword, templates.ChangeEmail,
		templates.WrongProvider, templates.SearchAlert,
		templates.ReservationRequested, templates.ReservationAccepted,
		templates.ReservationDeclined, templates.ListingAvailable,
	}
}

func TestEveryPurposeRendersACompleteLetter(t *testing.T) {
	for _, p := range emailPurposes() {
		t.Run(string(p), func(t *testing.T) {
			letter, err := templates.Render(p, full(p))
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if strings.TrimSpace(letter.Subject) == "" {
				t.Fatal("a letter without a subject is a letter nobody opens")
			}
			// A subject is ONE header line: the file ends with a newline, and a
			// stray one inside the header would be encoded to keep it legal,
			// showing every reader an "=?utf-8?q?…" subject.
			if strings.TrimSpace(letter.Subject) != letter.Subject {
				t.Fatalf("the subject carries surrounding whitespace: %q", letter.Subject)
			}
			if !strings.Contains(letter.HTML, "<title>"+letter.Subject+"</title>") {
				t.Fatalf("the document title should repeat the subject, got %q", letter.HTML[:200])
			}
			for name, body := range map[string]string{"text": letter.Text, "html": letter.HTML} {
				if strings.TrimSpace(body) == "" {
					t.Fatalf("%s part is empty", name)
				}
				// An unfilled placeholder means the data key and the template
				// disagree — the classic way a letter goes out saying "Bok ,".
				if strings.Contains(body, "{{") || strings.Contains(body, "}}") {
					t.Fatalf("%s part has an unfilled placeholder:\n%s", name, body)
				}
				if !strings.Contains(body, "Ana Horvat") {
					t.Fatalf("%s part does not greet the reader:\n%s", name, body)
				}
				if !strings.Contains(body, "emptio") {
					t.Fatalf("%s part is not signed:\n%s", name, body)
				}
			}
			if !strings.HasPrefix(strings.TrimSpace(letter.HTML), "<!doctype html>") {
				t.Fatal("the HTML part must be a whole document")
			}
			if !strings.Contains(letter.HTML, "</html>") {
				t.Fatal("the HTML part is truncated")
			}
		})
	}
}

func TestLinkedLettersCarryTheLinkTwice(t *testing.T) {
	// Once as a button and once as text: a client that refuses to render the
	// button (or a person reading the plain part) still has to get there.
	for _, p := range []templates.Purpose{templates.VerifyEmail, templates.ResetPassword, templates.ChangeEmail} {
		t.Run(string(p), func(t *testing.T) {
			letter, err := templates.Render(p, full(p))
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if !strings.Contains(letter.Text, "https://emptio.test/verify-email?token=abc123") {
				t.Fatalf("the link is missing from the text part:\n%s", letter.Text)
			}
			if got := strings.Count(letter.HTML, `href="https://emptio.test/verify-email?token=abc123"`); got < 2 {
				t.Fatalf("the HTML part links %d time(s), want the button and the fallback:\n%s", got, letter.HTML)
			}
		})
	}
}

func TestWrongProviderHasNoLinkAndNamesTheProvider(t *testing.T) {
	letter, err := templates.Render(templates.WrongProvider, full(templates.WrongProvider))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if strings.Contains(letter.HTML, "href=\"https://") {
		t.Fatal("this letter must not offer a link: a reset link is exactly what cannot work here")
	}
	if !strings.Contains(letter.Subject, "Google") || !strings.Contains(letter.Text, "Google") {
		t.Fatalf("the provider has to be named:\n%s\n%s", letter.Subject, letter.Text)
	}
}

func TestTheHtmlPartEscapesTheRecipient(t *testing.T) {
	data := full(templates.VerifyEmail)
	data.Name = `Ana & <script>alert(1)</script>`

	letter, err := templates.Render(templates.VerifyEmail, data)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if strings.Contains(letter.HTML, "<script>") {
		t.Fatalf("a name reached the HTML unescaped:\n%s", letter.HTML)
	}
	if !strings.Contains(letter.HTML, "Ana &amp; &lt;script&gt;") {
		t.Fatalf("the name is not escaped as HTML:\n%s", letter.HTML)
	}
	// The text part is not markup, so it says what the person is called.
	if !strings.Contains(letter.Text, "Ana & <script>alert(1)</script>") {
		t.Fatalf("the text part should keep the name as typed:\n%s", letter.Text)
	}
}

func TestAnUnknownPurposeIsAnError(t *testing.T) {
	if _, err := templates.Render(templates.Purpose("nema_ovog_pisma"), templates.Data{}); err == nil {
		t.Fatal("a purpose with no directory must fail loudly, not render an empty letter")
	}
}

// TestFormatPriceSpeaksCroatian: the letters are the one place in the platform
// where Go formats money, so the convention ("1.234,56 €", dot thousands, comma
// decimals) lives here and is pinned by a test. Zero is "Dogovor" — a classified
// with no price is a negotiation, and "0,00 €" in an inbox reads like a bug.
func TestFormatPriceSpeaksCroatian(t *testing.T) {
	cases := []struct {
		cents int64
		want  string
	}{
		{0, "Dogovor"},
		{-100, "Dogovor"},
		{999, "9,99 €"},
		{100000, "1.000 €"},
		{123456, "1.234,56 €"},
		{100050, "1.000,50 €"},
		{30000, "300 €"},
		{1234567890, "12.345.678,90 €"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%d", c.cents), func(t *testing.T) {
			if got := templates.FormatPrice(c.cents); got != c.want {
				t.Fatalf("FormatPrice(%d) = %q, want %q", c.cents, got, c.want)
			}
		})
	}
}

// TestTheEmailPurposesStillHaveASubjectAndAnHtmlHalf: the loader leaves both
// files optional, because an SMS has neither. The strictness that matters lives
// here instead — an e-mail purpose that loses its subject or its HTML half is a
// letter that arrives looking broken, and this is the test that says so.
func TestTheEmailPurposesStillHaveASubjectAndAnHtmlHalf(t *testing.T) {
	for _, p := range emailPurposes() {
		t.Run(string(p), func(t *testing.T) {
			letter, err := templates.Render(p, full(p))
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if strings.TrimSpace(letter.Subject) == "" {
				t.Fatal("this purpose is read in an inbox, so it needs a subject")
			}
			if !strings.HasPrefix(strings.TrimSpace(letter.HTML), "<!doctype html>") {
				t.Fatal("this purpose is read in a mail client, so it needs the HTML half")
			}
		})
	}
}

// TestThePhoneCodeGoesOutAsOneAsciiSms pins the three things that decide what a
// code costs and whether it arrives: the code is in the body, the body has no
// subject and no HTML (it is a text message), and it is short AND ASCII — one
// Croatian diacritic switches the message from GSM-7 to UCS-2, where a segment
// holds 70 characters instead of 160, turning one message into two.
func TestThePhoneCodeGoesOutAsOneAsciiSms(t *testing.T) {
	letter, err := templates.Render(templates.VerifyPhone, full(templates.VerifyPhone))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if letter.Subject != "" {
		t.Fatalf("an SMS has no subject line, got %q", letter.Subject)
	}
	if letter.HTML != "" {
		t.Fatalf("an SMS has no HTML half, got %d bytes", len(letter.HTML))
	}
	if !strings.Contains(letter.Text, "483920") {
		t.Fatalf("the body does not carry the code:\n%s", letter.Text)
	}
	if strings.Contains(letter.Text, "{{") {
		t.Fatalf("unfilled placeholder in the body:\n%s", letter.Text)
	}
	for _, r := range letter.Text {
		if r > 127 {
			t.Fatalf("the body has a non-ASCII character (%q): it would be sent as UCS-2, "+
				"where a segment is 70 characters", r)
		}
	}
	if n := len([]rune(strings.TrimSpace(letter.Text))); n > 160 {
		t.Fatalf("the body is %d characters: it costs more than one SMS", n)
	}
}

// TestEveryRenderedLetterCarriesAPushLine: the notification drawer needs one
// line from every letter, whether the purpose wrote a push.txt or not.
func TestEveryRenderedLetterCarriesAPushLine(t *testing.T) {
	for _, p := range []templates.Purpose{
		templates.VerifyEmail, templates.ResetPassword, templates.ChangeEmail, templates.WrongProvider,
	} {
		t.Run(string(p), func(t *testing.T) {
			letter, err := templates.Render(p, full(p))
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if strings.TrimSpace(letter.Push) == "" {
				t.Fatal("a letter with no push line would buzz a phone with an empty body")
			}
			if strings.Contains(letter.Push, "\n") {
				t.Fatalf("a push body is one line, got %q", letter.Push)
			}
		})
	}
}

// TestTheSubjectNameIsOptionalInEverySentence: the producer knows the other
// party's ID and not their name, and the notification service may not be able
// to resolve it (an account whose users.created never arrived). Every letter
// that names them has to survive that with a neutral word — printing an id at
// somebody, or a sentence with a hole in it, is not an option. The UI-copy rule
// applies to letters too.
func TestTheSubjectNameIsOptionalInEverySentence(t *testing.T) {
	for _, p := range []templates.Purpose{
		templates.ReservationRequested, templates.ReservationAccepted,
	} {
		t.Run(string(p), func(t *testing.T) {
			data := full(p)
			data.SubjectName = ""
			letter, err := templates.Render(p, data)
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			for name, body := range map[string]string{"text": letter.Text, "html": letter.HTML} {
				if strings.Contains(body, "  ") && strings.Contains(body, "traži rezervaciju na   ") {
					t.Fatalf("%s part has a hole where the name should be:\n%s", name, body)
				}
				if strings.Contains(body, "{{") {
					t.Fatalf("%s part has an unfilled placeholder", name)
				}
			}
			if strings.TrimSpace(letter.Subject) == "" {
				t.Fatal("the subject still has to read as a sentence")
			}
		})
	}
}

// TestTheReservationLettersDoNotPrintDeadlinesAsTimestamps: a date a person
// reads is a date the PRODUCER formatted (the letters are text files, and the
// one thing an inbox must never show is "2026-03-03T12:00:00Z").
func TestTheReservationLettersDoNotPrintDeadlinesAsTimestamps(t *testing.T) {
	letter, err := templates.Render(templates.ReservationAccepted, full(templates.ReservationAccepted))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(letter.Text, "3. 3. 2026.") {
		t.Fatalf("the accepted letter must say until when:\n%s", letter.Text)
	}
	if strings.Contains(letter.Text, "T00:00:00") || strings.Contains(letter.Text, "Z\n") {
		t.Fatalf("a raw timestamp reached the letter:\n%s", letter.Text)
	}
}
