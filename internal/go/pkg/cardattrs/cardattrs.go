// Package cardattrs renders the little attribute chips a listing card shows
// ("2019 · 132.000 km"). It lives in the shared module because TWO writers produce
// those chips and they have to agree — see
// docs/flows/events-and-shared-packages.md.
package cardattrs

import (
	"fmt"
	"strconv"
)

// Type is the value type of an attribute, mirroring the taxonomy's own three. It
// is part of a Def rather than a lookup because rendering depends on it: the same
// raw text is a NUMBER on one category and a STRING on another.
type Type string

const (
	TypeNumber  Type = "number"
	TypeString  Type = "string"
	TypeBoolean Type = "boolean"
)

// Def is the part of an attribute definition the cards need. The two callers keep
// their own richer types and map into this, so neither grows a field it does not
// use.
type Def struct {
	Key   string
	Label string
	Unit  string
	Type  Type
	// Searchable is the attribute's own flag from the schema. It decides which
	// keys a card falls back to when a category has no curated list.
	Searchable bool
}

// Value hands over one raw attribute value, reporting whether the listing carries
// it at all. It is a function rather than a map because the two callers hold
// different shapes and neither should have to copy its map into the other's.
type Value func(key string) (any, bool)

// Pair is one chip, the same shape in the search document and in the listing
// payload, so the client renders both without asking where they came from.
type Pair struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
	Unit  string `json:"unit"`
}

// Keys returns the attributes a card should show: the curated list when the
// taxonomy has one, otherwise up to three searchable non-booleans from the schema,
// booleans only as padding. The curated list wins outright, unfiltered — it is a
// human's decision about what matters in that category.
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
// key with no value, or an unparseable number, is skipped rather than rendered:
// "km: " on a card is worse than one chip fewer. No pairs is nil rather than an
// empty slice, so the field is absent from the payload and the document.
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

// render stringifies one value the way the index already does it — a number keeps
// its raw form (the client formats it for the locale), a boolean is "true"/"false"
// — and gives the SAME text for a typed value and for the raw string, which is what
// the anti-drift test asserts. false drops what cannot be parsed at all.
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
			// The typed-attribute rule on the stored string: only the literal
			// "true" is true.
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
