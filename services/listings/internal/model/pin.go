package model

import (
	"hash/fnv"
	"math"
)

// Pin provenance values (Listing.PinSource / ListingEvent.PinSource). A listing
// has no coordinates of its own: it points at a locations row, and the pinpoint
// every map surface reads is resolved server-side on one short ladder, so REST
// reads AND the Kafka event (and therefore the Meilisearch _geo) always agree.
// See docs/flows/listing-lifecycle.md.
const (
	PinSourceSeller   = "seller"
	PinSourceStreet   = "street"
	PinSourceLocation = "location"
)

// PinSpreadVersion identifies the spread algorithm below. Bumping it moves every
// already-published pin, so a bump also requires `make republish` to refresh the
// search index — hence the golden-vector test that pins this version's output.
const PinSpreadVersion = 1

// pinSpreadRadiusM caps the offset applied to a location centroid, per location
// type. Values stay well under the smallest "approximate area" circle
// (neighbourhood ≈ 3 km) so a spread pin never escapes the area drawn around it,
// while still being wide enough that co-located listings visibly separate.
var pinSpreadRadiusM = map[string]float64{
	LocationTypeNeighbourhood: 120,
	LocationTypeCity:          250,
	LocationTypeCounty:        800,
	LocationTypeCountry:       0,
}

// defaultPinSpreadRadiusM covers rows with an unknown or missing location type
// (treated like a default city).
const defaultPinSpreadRadiusM = 250

// metresPerDegreeLat converts a north-south distance in metres to degrees.
const metresPerDegreeLat = 111_320.0

// Coarse sanity box for a submitted pin: Croatia plus a generous pad. NOT a
// border test — a rectangle containing Istria necessarily contains Trieste — it
// only catches garbage. The check that rejects nonsense is the distance cap
// against the listing's own location row (service.maxPinDistanceM).
const (
	PinMinLat = 42.2
	PinMaxLat = 46.7
	PinMinLon = 13.3
	PinMaxLon = 19.6
)

// PinInSanityBox reports whether a coordinate pair falls inside that box.
func PinInSanityBox(lat, lon float64) bool {
	return lat >= PinMinLat && lat <= PinMaxLat && lon >= PinMinLon && lon <= PinMaxLon
}

// Pin is a point submitted by the sell page: the seller dragged/placed it
// (PinSourceSeller) or accepted a street suggestion (PinSourceStreet). It is the
// listing's exact location and always beats the deterministic spread.
//
// On Create/Update a nil *Pin means "this listing has no pin" — Create leaves it
// unpinned and Update clears any existing one.
type Pin struct {
	Lat    float64
	Lon    float64
	Source string
}

// DistanceM is the great-circle distance in metres between two coordinates
// (haversine). Used to sanity-check a submitted pin against its location row.
func DistanceM(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadiusM = 6_371_000.0
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthRadiusM * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// ApproximatePin derives a stable per-listing display point from a location
// centroid. Deterministic in (listingID, locationType), so pins never jitter
// between requests, refetches, restarts or platforms, while listings sharing a
// location spread apart instead of stacking on one point.
//
// The offset is a uniform point inside a disc: the angle and the distance come from two
// independent halves of an FNV-1a hash of the listing id, sqrt-distributed so points do
// not clump at the centre. Country rows return the centroid unchanged — they have no area
// circle and no pin worth spreading.
func ApproximatePin(listingID string, lat, lon float64, locationType string) (float64, float64) {
	radiusM, ok := pinSpreadRadiusM[locationType]
	if !ok {
		radiusM = defaultPinSpreadRadiusM
	}
	if radiusM <= 0 {
		return lat, lon
	}

	h := fnv.New64a()
	_, _ = h.Write([]byte(listingID))
	sum := h.Sum64()

	angle := float64(sum%1_000_000) / 1_000_000 * 2 * math.Pi
	unit := float64((sum>>32)%1_000_000) / 1_000_000
	distM := radiusM * math.Sqrt(unit)

	dLat := distM / metresPerDegreeLat
	dLon := dLat
	// Longitude degrees shrink towards the poles; guard the degenerate case
	// (and any malformed latitude) instead of dividing by ~zero.
	if cosLat := math.Cos(lat * math.Pi / 180); math.Abs(cosLat) > 0.0001 {
		dLon = distM / (metresPerDegreeLat * cosLat)
	}
	return lat + dLat*math.Sin(angle), lon + dLon*math.Cos(angle)
}
