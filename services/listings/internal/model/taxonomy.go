package model

// Category is a taxonomy entry; ParentID links into the same table (hierarchy).
type Category struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id"`
}

// AttributeType is the JSON value type of a category attribute.
type AttributeType string

// AttributeDef describes one attribute of a category (inherited from ancestors
// unless overridden). Key is the JSON key in listing.attributes. Values, when
// non-empty, restricts string attributes to an allowed set.
type AttributeDef struct {
	Key        string        `json:"key"`
	Label      string        `json:"label"`
	Type       AttributeType `json:"type"`
	Required   bool          `json:"required"`
	Searchable bool          `json:"searchable"`
	// InSearch marks attributes exposed in search UIs. For a category with a
	// curated search_template only the listed keys are true; every other
	// category exposes all its searchable attributes.
	InSearch bool     `json:"in_search"`
	Values   []string `json:"values,omitempty"`
	// Unit is the display unit appended to the value on cards, e.g. "km"
	// for mileage_km or "GB" for storage_gb. Empty means no unit.
	Unit string `json:"unit"`
}

const (
	LocationTypeCountry       = "country"
	LocationTypeCounty        = "county"
	LocationTypeCity          = "city"
	LocationTypeNeighbourhood = "neighbourhood"
)

const (
	AttrTypeNumber  AttributeType = "number"
	AttrTypeString  AttributeType = "string"
	AttrTypeBoolean AttributeType = "boolean"
)
