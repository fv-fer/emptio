package model

// Location is a single row of the unified locations table: country -> county
// (županija) -> city -> neighbourhood, each row's ParentID pointing at its parent
// in the same table. All rows carry their own lat/lon (small cities simply have
// no neighbourhood rows).
type Location struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Name     string   `json:"name"`
	ParentID *string  `json:"parent_id"`
	Lat      *float64 `json:"lat"`
	Lon      *float64 `json:"lon"`
}
