package notify_test

import (
	"strings"
	"testing"

	"github.com/fv-fer/emptio/services/auth-service/internal/notify/templates"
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
	}
}

func TestEveryPurposeRendersACompleteLetter(t *testing.T) {
	for _, p := range []templates.Purpose{
		templates.VerifyEmail, templates.ResetPassword, templates.ChangeEmail, templates.WrongProvider,
	} {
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
