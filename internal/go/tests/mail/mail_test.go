package mail_test

import (
	"context"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"

	sharedmail "github.com/fv-fer/emptio/internal/pkg/mail"
)

// The Croatian copy is full of diacritics, so the encoding is not a detail: a
// badly encoded header arrives as mojibake and a badly encoded body loses
// letters. These tests decode what would actually be sent, with the same
// standard library a client uses.

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func cfg() sharedmail.Config {
	return sharedmail.Config{From: "no-reply@emptio.test", FromName: "Emptio", Host: "localhost", Port: 1025, TLS: "none"}
}

// buildOver is the unexported builder reached through the package's own Send
// path: New with an empty host refuses to send, so the renderer is exercised
// through a local SMTP-free entry point instead.
func render(t *testing.T, m sharedmail.Message) string {
	t.Helper()
	raw, err := sharedmail.Render(cfg(), m)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return string(raw)
}

func TestPlainTextLetterIsReadableAndDecodes(t *testing.T) {
	raw := render(t, sharedmail.Message{
		To:      "ana@example.com",
		Subject: "Potvrdite svoju e-poštu",
		Text:    "Bok Ana,\n\npotvrdite adresu na poveznici:\nhttps://emptio.test/verify-email?token=abc\n\nHvala!",
	})

	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("the rendered letter must be a valid message: %v", err)
	}
	if got := msg.Header.Get("To"); got != "ana@example.com" {
		t.Fatalf("To = %q", got)
	}
	// The subject is an encoded word; decoding it is what a client does.
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("decode subject: %v", err)
	}
	if subject != "Potvrdite svoju e-poštu" {
		t.Fatalf("subject = %q, want the Croatian text intact", subject)
	}
	if !strings.Contains(msg.Header.Get("Subject"), "=?utf-8?") {
		t.Fatalf("a non-ASCII subject must be encoded, got %q", msg.Header.Get("Subject"))
	}

	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatalf("decode body: %v", err)
	}
	for _, want := range []string{"Bok Ana", "verify-email?token=abc", "Hvala!"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("body is missing %q:\n%s", want, body)
		}
	}
}

func TestHTMLLetterCarriesBothAlternatives(t *testing.T) {
	raw := render(t, sharedmail.Message{
		To:      "ana@example.com",
		Subject: "Nova adresa e-pošte",
		Text:    "tekstualna verzija",
		HTML:    "<p>HTML verzija</p>",
	})

	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("Content-Type = %q (%v), want multipart/alternative", msg.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	seen := map[string]string{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("part: %v", err)
		}
		body, _ := io.ReadAll(quotedprintable.NewReader(part))
		seen[part.Header.Get("Content-Type")] = string(body)
	}
	if seen["text/plain; charset=UTF-8"] != "tekstualna verzija" {
		t.Fatalf("plain part = %q", seen["text/plain; charset=UTF-8"])
	}
	if seen["text/html; charset=UTF-8"] != "<p>HTML verzija</p>" {
		t.Fatalf("html part = %q", seen["text/html; charset=UTF-8"])
	}
}

func TestUnconfiguredMailerRefusesInsteadOfPretending(t *testing.T) {
	s := sharedmail.New(sharedmail.Config{}, testLogger())
	err := s.Send(context.Background(), sharedmail.Message{To: "ana@example.com", Subject: "x", Text: "y"})
	if err == nil {
		t.Fatal("a mailer with no MAIL_HOST must fail loudly, not silently do nothing")
	}
	if !strings.Contains(err.Error(), "MAIL_HOST") {
		t.Fatalf("error should name the missing setting: %v", err)
	}
}

// A header value is not a place for a newline. Go's net/smtp guards the ENVELOPE
// (validateLine on MAIL/RCPT); the headers are written here, and a CRLF in an
// address or a subject simply starts the next header.
func TestAddressWithANewlineIsRefused(t *testing.T) {
	raw, err := sharedmail.Render(cfg(), sharedmail.Message{
		To:      "ana@example.com\r\nBcc: victim@example.com",
		Subject: "Potvrdite svoju e-poštu",
		Text:    "tijelo",
	})
	if err == nil {
		t.Fatalf("an address carrying a newline must be refused, rendered:\n%s", raw)
	}
	if !strings.Contains(err.Error(), "recipient") {
		t.Fatalf("the error should name the recipient: %v", err)
	}
}

func TestSubjectWithANewlineCannotStartAHeader(t *testing.T) {
	raw := render(t, sharedmail.Message{
		To:      "ana@example.com",
		Subject: "Potvrdite\r\nBcc: victim@example.com",
		Text:    "tijelo",
	})

	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("the rendered letter must still be a valid message: %v", err)
	}
	if got := msg.Header.Get("Bcc"); got != "" {
		t.Fatalf("the subject injected a header: Bcc = %q", got)
	}
	// The newline is still IN the subject — it just travels encoded, where it
	// cannot end a line.
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("decode subject: %v", err)
	}
	if subject != "Potvrdite\r\nBcc: victim@example.com" {
		t.Fatalf("subject = %q", subject)
	}
}
