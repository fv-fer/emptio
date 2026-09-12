package model

// Street is one named street of a city, derived from the OpenStreetMap extract
// by `make maps-streets` and loaded by `make load-streets`
// (docs/plans/listing-pins.md, stage P2). It is the vocabulary the sell page
// suggests street names from, and the thing a typed street resolves against —
// there is no geocoder in the stack.
//
// NameNorm is the matching form of Name (lower-case, unaccented, collapsed
// whitespace) computed by Postgres on insert, so a seller may type
// "crnomerec" for "Črnomerec" and still land on the right street. Lat/Lon are
// the point at half the street's polyline length: a better "where is this
// street" answer than a bounding-box centre.
type Street struct {
	ID string `json:"id"`
	// CityID is the seeded `locations` row the street was assigned to (a city,
	// never a neighbourhood — the sell page suggests within the chosen city).
	CityID string `json:"city_id"`
	Name   string `json:"name"`
	// NameNorm is read back from the database; it is not an input.
	NameNorm string  `json:"-"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	// SegmentCount is how many OSM way segments were merged into this street —
	// a cheap popularity proxy used to rank suggestions.
	SegmentCount int `json:"segment_count"`
}
