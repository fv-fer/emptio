// Package model defines the search service's stored shapes: a saved search
// ("remind me"), the alert one sweep produces, and the recent-search entry the
// search box offers back.
package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Filters is a saved search's filter set: exactly the fields /api/v1/search accepts,
// so a saved search is literally the URL the person had on screen. Money is stored in
// EUROS and scaled to cents only when the sweep builds an index query, which is what
// makes that round-trip through the UI unchanged.
type Filters struct {
	LocationID  string             `json:"location_id,omitempty"`
	LocationIDs []string           `json:"location_ids,omitempty"`
	CategoryID  string             `json:"category_id,omitempty"`
	CategoryIDs []string           `json:"category_ids,omitempty"`
	Condition   string             `json:"condition,omitempty"`
	PriceMin    *int64             `json:"price_min,omitempty"`
	PriceMax    *int64             `json:"price_max,omitempty"`
	Lat         *float64           `json:"lat,omitempty"`
	Lon         *float64           `json:"lon,omitempty"`
	RadiusKm    float64            `json:"radius_km,omitempty"`
	AttrMin     map[string]float64 `json:"attr_min,omitempty"`
	AttrMax     map[string]float64 `json:"attr_max,omitempty"`
	AttrEq      map[string]string  `json:"attr_eq,omitempty"`
	// Sort is accepted from the client and deliberately ignored: how results
	// are ordered is not part of what a search IS, and storing it would make
	// "the same search" depend on which tab somebody was looking at.
	Sort string `json:"-"`
}

// Empty reports whether this is a search with nothing to match on. A reminder
// for "everything" would mail the whole catalogue, so the API refuses it.
func (f Filters) Empty() bool {
	return f.LocationID == "" && len(f.LocationIDs) == 0 &&
		f.CategoryID == "" && len(f.CategoryIDs) == 0 &&
		f.Condition == "" && f.PriceMin == nil && f.PriceMax == nil &&
		f.Lat == nil && len(f.AttrMin) == 0 && len(f.AttrMax) == 0 && len(f.AttrEq) == 0
}

// Canonical is the stable JSON of the filter set. encoding/json sorts map keys,
// so two equal filter sets always serialize to the same bytes — which is what
// makes the fingerprint (and therefore the idempotent button) work.
func (f Filters) Canonical() string {
	f.Sort = ""
	b, err := json.Marshal(f)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// Fingerprint identifies a search: the free text plus the canonical filters.
// Pressing "remind me" twice converges on one row instead of creating a twin
// that mails twice.
func Fingerprint(q string, f Filters) string {
	sum := sha256.Sum256([]byte(q + "|" + f.Canonical()))
	return hex.EncodeToString(sum[:])
}

// QueryString renders the filter set as the query string /search reads, so the
// alert's "vidi sve" link opens the same results the reminder was set on.
func (f Filters) QueryString() string {
	v := map[string]string{}
	set := func(k, val string) {
		if val != "" {
			v[k] = val
		}
	}
	set("location_id", f.LocationID)
	set("category_id", f.CategoryID)
	set("condition", f.Condition)
	if len(f.LocationIDs) > 0 {
		set("location_ids", strings.Join(f.LocationIDs, ","))
	}
	if len(f.CategoryIDs) > 0 {
		set("category_ids", strings.Join(f.CategoryIDs, ","))
	}
	if f.PriceMin != nil {
		set("price_min", strconv.FormatInt(*f.PriceMin, 10))
	}
	if f.PriceMax != nil {
		set("price_max", strconv.FormatInt(*f.PriceMax, 10))
	}
	if f.Lat != nil && f.Lon != nil {
		set("lat", strconv.FormatFloat(*f.Lat, 'f', -1, 64))
		set("lon", strconv.FormatFloat(*f.Lon, 'f', -1, 64))
		if f.RadiusKm > 0 {
			set("radius_km", strconv.FormatFloat(f.RadiusKm, 'f', -1, 64))
		}
	}
	for k, val := range f.AttrEq {
		set("attr_"+k, val)
	}
	for k, val := range f.AttrMin {
		set("attr_"+k+"_min", strconv.FormatFloat(val, 'f', -1, 64))
	}
	for k, val := range f.AttrMax {
		set("attr_"+k+"_max", strconv.FormatFloat(val, 'f', -1, 64))
	}
	// Keys are written in a fixed order for the same reason the fingerprint is
	// canonical: the same search has to produce the same URL twice.
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := ""
	for _, k := range keys {
		if out != "" {
			out += "&"
		}
		out += k + "=" + url.QueryEscape(v[k])
	}
	return out
}

// QueryURL builds the absolute search URL an alert links to.
func QueryURL(baseURL, q string, f Filters) string {
	qs := f.QueryString()
	if q != "" {
		if qs != "" {
			qs = "q=" + url.QueryEscape(q) + "&" + qs
		} else {
			qs = "q=" + url.QueryEscape(q)
		}
	}
	if qs == "" {
		return baseURL + "/search"
	}
	return fmt.Sprintf("%s/search?%s", baseURL, qs)
}
