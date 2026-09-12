package model_test

import (
	"math"
	"strconv"
	"testing"

	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestPinSourceConstants(t *testing.T) {
	if model.PinSourceSeller != "seller" || model.PinSourceStreet != "street" || model.PinSourceLocation != "location" {
		t.Fatalf("unexpected pin source constants: %q %q %q",
			model.PinSourceSeller, model.PinSourceStreet, model.PinSourceLocation)
	}
}

func TestApproximatePinDeterministic(t *testing.T) {
	const id = "3236e5e0ebf639f2edae4992cf8f3f62"
	lat, lon := 45.84264, 15.96223
	wantLat, wantLon := model.ApproximatePin(id, lat, lon, model.LocationTypeCity)
	for i := 0; i < 100; i++ {
		gotLat, gotLon := model.ApproximatePin(id, lat, lon, model.LocationTypeCity)
		if gotLat != wantLat || gotLon != wantLon {
			t.Fatalf("call %d drifted: got %v, %v want %v, %v", i, gotLat, gotLon, wantLat, wantLon)
		}
	}
	// Distinct listings never share a point (the whole point of the spread).
	otherLat, otherLon := model.ApproximatePin("35602331ce3a742600f6ad6a1f9f158a", lat, lon, model.LocationTypeCity)
	if otherLat == wantLat && otherLon == wantLon {
		t.Fatalf("two listings landed on the same point: %v, %v", otherLat, otherLon)
	}
}

// TestApproximatePinSeparatesColocatedListings is the acceptance case: the six
// live listings on the Zagreb city row must come out as six distinct points.
func TestApproximatePinSeparatesColocatedListings(t *testing.T) {
	ids := []string{
		"3236e5e0ebf639f2edae4992cf8f3f62",
		"35602331ce3a742600f6ad6a1f9f158a",
		"ca6f39c17c7fd945e44a026e54585054",
		"b72a41327ade9ff179f7ce037b20419f",
		"0032e4728bb23e75d573fbe43e9a27d4",
		"4dbe21d8476e6ef755393344e45cac76",
	}
	seen := map[[2]float64]string{}
	for _, id := range ids {
		lat, lon := model.ApproximatePin(id, 45.84264, 15.96223, model.LocationTypeCity)
		key := [2]float64{lat, lon}
		if prev, dup := seen[key]; dup {
			t.Fatalf("%s and %s share a point", prev, id)
		}
		seen[key] = id
	}
	if len(seen) != len(ids) {
		t.Fatalf("got %d distinct points for %d listings", len(seen), len(ids))
	}
}

func TestApproximatePinWithinRadius(t *testing.T) {
	// Mirrors pinSpreadRadiusM in the model package: the offset must stay inside
	// the type's radius so a spread pin never leaves its "approximate area".
	radii := map[string]float64{
		model.LocationTypeNeighbourhood: 120,
		model.LocationTypeCity:          250,
		model.LocationTypeCounty:        800,
	}
	lat, lon := 45.5549, 18.6955
	for locType, radius := range radii {
		for _, id := range sampleIDs(500) {
			gotLat, gotLon := model.ApproximatePin(id, lat, lon, locType)
			dist := haversineM(lat, lon, gotLat, gotLon)
			if dist > radius+1e-6 {
				t.Fatalf("%s %s: offset %.2f m exceeds %.0f m", id, locType, dist, radius)
			}
		}
	}
}

func TestApproximatePinUsesTheFullDisc(t *testing.T) {
	// sqrt-distributed radius: a plain uniform distance would clump near the
	// centroid, so the mean offset should sit well past half the radius.
	const radius = 250.0
	lat, lon := 45.84264, 15.96223
	var sum float64
	ids := sampleIDs(400)
	for _, id := range ids {
		gotLat, gotLon := model.ApproximatePin(id, lat, lon, model.LocationTypeCity)
		sum += haversineM(lat, lon, gotLat, gotLon)
	}
	mean := sum / float64(len(ids))
	if mean < radius*0.55 || mean > radius*0.8 {
		t.Fatalf("mean offset %.1f m outside the expected 0.55–0.8 × %.0f m band", mean, radius)
	}
}

func TestApproximatePinCountryUnchanged(t *testing.T) {
	lat, lon := 45.36584, 15.65752
	gotLat, gotLon := model.ApproximatePin("4dbe21d8476e6ef755393344e45cac76", lat, lon, model.LocationTypeCountry)
	if gotLat != lat || gotLon != lon {
		t.Fatalf("country row moved: got %v, %v want %v, %v", gotLat, gotLon, lat, lon)
	}
}

func TestApproximatePinUnknownTypeUsesDefaultRadius(t *testing.T) {
	lat, lon := 45.84264, 15.96223
	gotLat, gotLon := model.ApproximatePin("3236e5e0ebf639f2edae4992cf8f3f62", lat, lon, "")
	if dist := haversineM(lat, lon, gotLat, gotLon); dist <= 0 || dist > 250+1e-6 {
		t.Fatalf("unknown type offset %.2f m outside (0, 250]", dist)
	}
}

// TestApproximatePinGoldenVectors freezes the output of PinSpreadVersion 1.
// A failure here means a refactor silently moved every already-published pin:
// that is only acceptable together with a version bump and `make republish`.
func TestApproximatePinGoldenVectors(t *testing.T) {
	cases := []struct {
		id, locType      string
		lat, lon         float64
		wantLat, wantLon float64
	}{
		{"3236e5e0ebf639f2edae4992cf8f3f62", model.LocationTypeCity, 45.84264, 15.96223, 45.844023164643, 15.960571075592},
		{"35602331ce3a742600f6ad6a1f9f158a", model.LocationTypeCity, 45.84264, 15.96223, 45.843367790330, 15.962612112732},
		{"f3610cee4b37618ff6cb7bac334d9448", model.LocationTypeNeighbourhood, 45.553, 18.66, 45.553695664430, 18.660176397062},
		{"b9d5e74a5de5a6240894371109e33515", model.LocationTypeNeighbourhood, 45.811, 15.976, 45.810553224101, 15.977380146951},
		{"test-lst-1", model.LocationTypeCounty, 45.70176, 16.23471, 45.704375840717, 16.239238879060},
		{"test-lst-1", "unknown", 43.51164, 16.43997, 43.512457450224, 16.441332894838},
	}
	for _, c := range cases {
		gotLat, gotLon := model.ApproximatePin(c.id, c.lat, c.lon, c.locType)
		if math.Abs(gotLat-c.wantLat) > 1e-9 || math.Abs(gotLon-c.wantLon) > 1e-9 {
			t.Errorf("%s/%s: got %.12f, %.12f — want %.12f, %.12f",
				c.id, c.locType, gotLat, gotLon, c.wantLat, c.wantLon)
		}
	}
}

// sampleIDs produces deterministic pseudo-ids (ids are only ever hashed, so a
// fixed list keeps the statistical tests reproducible).
func sampleIDs(n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, "sample-"+strconv.Itoa(i))
	}
	return out
}

func TestPinInSanityBox(t *testing.T) {
	cases := []struct {
		name     string
		lat, lon float64
		want     bool
	}{
		{"zagreb", 45.8131, 15.9775, true},
		{"split", 43.5081, 16.4402, true},
		{"ilok (eastern tip)", 45.2239, 19.3769, true},
		{"prevlaka (southern tip)", 42.4000, 18.5200, true},
		{"a neighbour inside the pad (Trieste) — the box is not a border test", 45.6495, 13.7768, true},
		{"vienna", 48.2082, 16.3738, false},
		{"an unset pin sent as 0,0", 0, 0, false},
		{"lat/lon swapped from a Croatian address", 15.9775, 45.8131, false},
		{"just outside the south edge", 42.1, 16.0, false},
		{"just outside the east edge", 45.0, 19.7, false},
	}
	for _, c := range cases {
		if got := model.PinInSanityBox(c.lat, c.lon); got != c.want {
			t.Errorf("%s: PinInSanityBox(%v, %v) = %v, want %v", c.name, c.lat, c.lon, got, c.want)
		}
	}
}

func TestDistanceM(t *testing.T) {
	if d := model.DistanceM(45.8131, 15.9775, 45.8131, 15.9775); d != 0 {
		t.Fatalf("distance to itself = %v, want 0", d)
	}
	// Zagreb → Split is ~259 km as the crow flies.
	if d := model.DistanceM(45.8131, 15.9775, 43.5081, 16.4402); d < 250_000 || d > 270_000 {
		t.Fatalf("Zagreb → Split = %.0f m, want ~259 km", d)
	}
	// ~0.009 degrees of latitude is ~1 km, which is the scale the pin sanity cap
	// works at.
	if d := model.DistanceM(45.0, 16.0, 45.009, 16.0); d < 950 || d > 1050 {
		t.Fatalf("0.009° north = %.0f m, want ~1 km", d)
	}
}

// haversineM is the great-circle distance in metres between two coordinates.
func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadiusM = 6_371_000.0
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthRadiusM * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
