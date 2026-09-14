// Package templates holds the letters auth-service sends: one directory per
// purpose, and all of their text.
//
// The copy is FILES rather than Go string literals because it is the part of a
// letter that changes — a wording fix, a new sentence about a deadline, a
// translation — and none of that should mean editing a fmt.Sprintf with six
// arguments and hoping the placeholders still line up. The code in the sibling
// package decides WHO gets a letter and WHAT link it carries; these files decide
// what it says.
//
//	<internal/notify>/
//	├── notify.go                 the four letters, the links, the sending
//	└── templates/
//	    ├── templates.go          this file: load, fill, escape
//	    ├── layout.html           the shell every HTML letter is built into
//	    ├── verify_email/         subject.txt · body.txt · body.html
//	    ├── reset_password/       …
//	    ├── change_email/         …
//	    └── wrong_provider/       …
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
	"strings"
	"sync"
	texttemplate "text/template"
)

// The embedded letters. Every purpose directory is embedded whole, so adding a
// file to one is enough for it to be compiled into the binary.
//
//go:embed layout.html */subject.txt */body.txt */body.html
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
	// Subject is filled in BY THE RENDERER, from the subject template, before
	// the HTML is built — so the document's <title> can say the same thing as
	// the inbox line without every caller passing it twice.
	Subject string
}

// Letter is one rendered letter, ready for the transport.
type Letter struct {
	Subject string
	Text    string
	HTML    string
}

// The layout's template NAME is its file's base name, which is how ParseFS names
// everything it reads. It is a constant next to the embed pattern above on
// purpose: renaming the file breaks this line's embed first, so the two cannot
// drift apart silently.
const layoutName = "layout.html"

// set is one purpose's parsed templates: the subject, the plain-text body, and
// the HTML shell with its content.
type set struct {
	subject *texttemplate.Template
	text    *texttemplate.Template
	page    *htmltemplate.Template
}

var (
	mu    sync.Mutex
	cache = map[Purpose]*set{}
)

// Render fills the letter for one purpose. A missing template file or an
// unknown purpose is an error, never an empty letter: a person waiting for a
// verification link is the last reader who should receive a blank page.
func Render(p Purpose, data Data) (Letter, error) {
	s, err := load(p)
	if err != nil {
		return Letter{}, err
	}
	var subject, text, page bytes.Buffer
	if err := s.subject.Execute(&subject, data); err != nil {
		return Letter{}, fmt.Errorf("templates: %s subject: %w", p, err)
	}
	// Trimmed, because a subject IS one header line: the file ends with a
	// newline, and a trailing one would travel inside the header — it would be
	// Q-encoded to keep it legal (see pkg/mail), turning a plain ASCII subject
	// into "=?utf-8?q?…" in every inbox.
	data.Subject = strings.TrimSpace(subject.String())
	if err := s.text.Execute(&text, data); err != nil {
		return Letter{}, fmt.Errorf("templates: %s text: %w", p, err)
	}
	if err := s.page.ExecuteTemplate(&page, layoutName, data); err != nil {
		return Letter{}, fmt.Errorf("templates: %s html: %w", p, err)
	}
	return Letter{Subject: data.Subject, Text: text.String(), HTML: page.String()}, nil
}

// load parses a purpose once and keeps it. Parsing per letter would also work
// (these are four small files), but a letter is sent inside a request handler
// and the parse is pure waste after the first one.
func load(p Purpose) (*set, error) {
	mu.Lock()
	defer mu.Unlock()
	if s, ok := cache[p]; ok {
		return s, nil
	}
	dir := string(p)
	subject, err := texttemplate.ParseFS(files, dir+"/subject.txt")
	if err != nil {
		return nil, fmt.Errorf("templates: %s: %w", p, err)
	}
	text, err := texttemplate.ParseFS(files, dir+"/body.txt")
	if err != nil {
		return nil, fmt.Errorf("templates: %s: %w", p, err)
	}
	// The layout is parsed with the body, which defines "content" and may
	// override "preheader" — the hidden line an inbox shows next to the subject.
	page, err := htmltemplate.ParseFS(files, "layout.html", dir+"/body.html")
	if err != nil {
		return nil, fmt.Errorf("templates: %s: %w", p, err)
	}
	s := &set{subject: subject, text: text, page: page}
	cache[p] = s
	return s, nil
}
