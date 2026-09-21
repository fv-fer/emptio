// Package cardattrs renders the little attribute chips a listing card shows
// ("2019 · 132.000 km").
//
// It lives in the shared module because TWO writers produce those chips and they
// have to agree: search-service projects them into the Meilisearch document
// (where the grid, the home rows, the map popups and the similar rail read them
// from), and listings-service renders them onto its own listing payload (where
// the saved page, the recently-viewed row and the listing page read them). A
// card that says "2019 · 132.000 km" in the grid and nothing at all on the saved
// page is the bug this package exists to prevent, and it is a real one: the
// recently-viewed row showed chips when you were signed in (it came from the
// index) and none when you were not (it came from listings-service).
//
// The rules are two: WHICH attributes a card shows (Keys), and HOW a value is
// rendered (Pairs). Everything else about a card belongs to the client.
package cardattrs

import (
	"fmt"
	"strconv"
)

// Type is the value type of an attribute, mirroring the taxonomy's own three.
// It is part of a Def rather than a separate lookup because rendering depends on
// it: the same raw text "132000.50" is a NUMBER on one category and a STRING on
// another, and the two render differently on purpose.
type Type string

const (
	TypeNumber  Type = "number"
	TypeString  Type = "string"
	TypeBoolean Type = "boolean"
)

// Def is the part of an attribute definition the cards need. The two callers
// keep their own richer types (listings' model.AttributeDef, search's
// taxonomy.AttrDef) and map into this, so neither has to grow a field it does
// not use.
type Def struct {
	Key   string
	Label string
	Unit  string
	Type  Type
	// Searchable is the attribute's own flag from the schema. It decides which
	// keys a card falls back to when a category has no curated list.
	Searchable bool
}

// Value hands over one raw attribute value, reporting whether the listing
// carries it at all. It is a function rather than a map because the two callers
// hold different shapes — listings stores a map[string]string straight from its
// JSONB column, the index consumer holds a map[string]any of typed values — and
// neither should have to copy its map into the other's shape.
type Value func(key string) (any, bool)

// Pair is one chip. It is what the search document's card_attrs holds and what
// the listing payload's card_attrs holds: one shape, so the client renders both
// without asking where they came from.
type Pair struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
	Unit  string `json:"unit"`
}

// Keys returns the attributes a card should show for a category: the curated
// list when the taxonomy has one, otherwise up to three derived from the
// resolved schema — the searchable non-booleans first (the interesting facts),
// booleans only as padding.
//
// The curated list wins outright rather than being filtered: it is a human's
// decision about what matters in that category ("godina · kilometraža" for a
// car), and a key in it that the schema does not define is simply one the
// listing never carries.
func Keys(defs []Def, curated []string) []string {
	if len(curated) > 0 {
		return curated
	}
	var primary, fallback []string
	for _, d := range defs {
		if !d.Searchable {
			continue
		}
		if d.Type == TypeBoolean {
			fallback = append(fallback, d.Key)
		} else if len(primary) < 3 {
			primary = append(primary, d.Key)
		}
	}
	out := append(primary, fallback...)
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// Pairs renders the values a listing actually carries, in the curated order. A
// key the listing has no value for is skipped rather than rendered as an empty
// chip, and an unparseable number is skipped too: "km: " on a card is worse than
// one chip fewer.
//
// A result with no pairs is nil rather than an empty slice, which is what every
// caller wants — the field is then absent from the payload and the document
// instead of being present and empty.
func Pairs(at Value, defs []Def, curated []string) []Pair {
	keys := Keys(defs, curated)
	if len(keys) == 0 {
		return nil
	}
	byKey := make(map[string]Def, len(defs))
	for _, d := range defs {
		byKey[d.Key] = d
	}
	out := make([]Pair, 0, len(keys))
	for _, k := range keys {
		raw, ok := at(k)
		if !ok {
			continue
		}
		def := byKey[k]
		value, ok := render(raw, def.Type)
		if !ok {
			continue
		}
		out = append(out, Pair{Key: k, Label: def.Label, Value: value, Unit: def.Unit})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// render stringifies one value the way the index already does it, which is the
// whole point of the shared helper: a number keeps its raw form (the client
// formats it for the locale) and a boolean is "true"/"false".
//
// It accepts both shapes a caller may hold — a typed value (float64/bool, from
// the consumer's typed attributes) and the raw string (from listings'
// attributes column) — and produces the SAME text for both, which is what makes
// the anti-drift test in listings-service meaningful.
//
// The second return is false for a value that cannot be rendered at all: a
// number that does not parse is dropped rather than shown as its own text, so a
// seller's typo never becomes a chip that contradicts the filter it feeds.
func render(v any, t Type) (string, bool) {
	switch t {
	case TypeNumber:
		switch n := v.(type) {
		case float64:
			return strconv.FormatFloat(n, 'f', -1, 64), true
		case float32:
			return strconv.FormatFloat(float64(n), 'f', -1, 32), true
		case int:
			return strconv.Itoa(n), true
		case int64:
			return strconv.FormatInt(n, 10), true
		case string:
			f, err := strconv.ParseFloat(n, 64)
			if err != nil {
				return "", false
			}
			return strconv.FormatFloat(f, 'f', -1, 64), true
		default:
			return "", false
		}
	case TypeBoolean:
		switch b := v.(type) {
		case bool:
			if b {
				return "true", true
			}
			return "false", true
		case string:
			// The typed-attribute rule, applied to the string the seller's
			// listing actually stores: only the literal "true" is true.
			if b == "true" {
				return "true", true
			}
			return "false", true
		default:
			return "", false
		}
	default:
		switch s := v.(type) {
		case string:
			return s, true
		case nil:
			return "", false
		default:
			return fmt.Sprint(v), true
		}
	}
}
