// Command load-streets loads the street-name lookup into Postgres from the
// artifact `make maps-streets` produces out of the OSM extract
// (docs/plans/listing-pins.md, stage P2). Run via `make load-streets` after
// `make maps-streets`; requires `make up`. Idempotent — re-running converges the
// table to the artifact (upsert + prune, like the seeders).
//
// Two things happen here that the extract deliberately does NOT do, because both
// need the seeded taxonomy:
//
//  1. Assignment: every street way is attached to its nearest seeded city or
//     neighbourhood. The sell page only offers seeded locations, so streets must
//     be bucketed by the same vocabulary — a street is then suggested inside the
//     city the seller actually picked. Ways farther than -cap-km from any seeded
//     row are dropped.
//
//  2. Clustering: OSM splits one street into many ways. Ways sharing a name that
//     lie within -cluster-m of each other become ONE street row whose point is
//     the length-weighted mean of its pieces, so "Ilica" is one suggestion and
//     not forty, while two genuinely separate same-named streets stay apart.
package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
)

// streetWay is one line of the artifact: a named OSM way reduced to the point at
// half its length.
type streetWay struct {
	Name string  `json:"n"`
	Kind string  `json:"h"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Len  float64 `json:"len"`
}

// street accumulates the ways of one street (one connected component of a
// (city, name) group).
type street struct {
	cityID  string
	name    string
	key     string
	sumLat  float64 // length-weighted, so a long piece counts for more
	sumLon  float64
	weight  float64
	members int
}

func (s *street) add(w streetWay) {
	weight := math.Max(w.Len, 1)
	s.sumLat += w.Lat * weight
	s.sumLon += w.Lon * weight
	s.weight += weight
	s.members++
}

func (s *street) lat() float64 { return s.sumLat / s.weight }
func (s *street) lon() float64 { return s.sumLon / s.weight }

func main() {
	streetsPath := flag.String("streets", envOr("STREETS_FILE", "/streets/streets.jsonl.gz"), "gzipped JSONL artifact from `make maps-streets`")
	dsn := flag.String("dsn", envOr("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/listings?sslmode=disable"), "postgres DSN")
	capKm := flag.Float64("cap-km", 15, "drop ways farther than this from every seeded location")
	clusterM := flag.Float64("cluster-m", 500, "merge same-named ways within this distance into one street")
	flag.Parse()

	started := time.Now()
	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, *dsn)
	if err != nil {
		log.Fatalf("repository: %v", err)
	}
	defer repo.Close()

	locations, err := repo.AllLocations(ctx)
	if err != nil {
		log.Fatalf("load locations: %v", err)
	}
	targets := assignmentTargets(locations)
	if len(targets) == 0 {
		log.Fatal("no cities/neighbourhoods in `locations` — run `make seed-taxonomy` first")
	}
	fmt.Printf("assigning against %d seeded cities/neighbourhoods\n", len(targets))

	ways, err := readStreets(*streetsPath)
	if err != nil {
		log.Fatalf("read %s: %v", *streetsPath, err)
	}
	fmt.Printf("read %d named street ways from %s\n", len(ways), *streetsPath)

	rows, stats := buildStreets(ways, targets, *capKm, *clusterM)
	fmt.Printf("assigned %d ways to %d streets in %d cities (%d dropped beyond %.0f km, %d extra way-pieces merged)\n",
		stats.assigned, len(rows), stats.cities, stats.tooFar, *capKm, stats.mergedPieces)

	loaded, pruned, err := repo.ReplaceStreets(ctx, rows)
	if err != nil {
		log.Fatalf("load streets: %v", err)
	}
	total, err := repo.CountStreets(ctx)
	if err != nil {
		log.Fatalf("count streets: %v", err)
	}
	fmt.Printf("streets table converged: %d rows loaded, %d pruned, %d total\n", loaded, pruned, total)

	printSamples(ctx, repo, rows)
	fmt.Printf("done in %s\n", time.Since(started).Round(time.Second))
}

// assignmentTargets keeps the rows a street can belong to: cities and
// neighbourhoods. Counties and the country are far too coarse, and the sell page
// never offers a street for them.
func assignmentTargets(locations []model.Location) []model.Location {
	out := make([]model.Location, 0, len(locations))
	for _, loc := range locations {
		if loc.Lat == nil || loc.Lon == nil {
			continue
		}
		if loc.Type == model.LocationTypeCity || loc.Type == model.LocationTypeNeighbourhood {
			out = append(out, loc)
		}
	}
	return out
}

type buildStats struct {
	assigned, tooFar, mergedPieces, cities int
}

// buildStreets assigns every way to a seeded location and merges nearby
// same-named ways into single streets.
//
// The merge is a union-find over each (city, name) group: two ways join when
// they lie within clusterM of each other, and each connected component becomes
// one street. Greedy "attach to the nearest cluster so far" was tried first and
// fragmented long streets — a 2.3 km street mapped as 35 pieces came out as
// three suggestions, because whether two clusters merged depended on the order
// the ways happened to arrive in (measured on Ilica in Zagreb). Union-find is
// order-independent.
//
// Ids are derived from the sorted position within the name group, so the same
// artifact always produces the same rows: re-running the loader is a no-op.
func buildStreets(ways []streetWay, targets []model.Location, capKm, clusterM float64) ([]model.Street, buildStats) {
	var stats buildStats
	capM := capKm * 1000

	type assigned struct {
		way    streetWay
		cityID string
	}
	// Group key → the ways of that name in that city.
	groups := map[string][]assigned{}
	order := make([]string, 0, len(ways))

	for _, w := range ways {
		target, dist := nearestTarget(w.Lat, w.Lon, targets)
		if target == nil || dist > capM {
			stats.tooFar++
			continue
		}
		stats.assigned++
		// nameKey is a *grouping* key only — the matching form is computed by
		// Postgres on insert — folding case, whitespace and the diacritics
		// Croatian sellers routinely omit, so "Črnomerec" and "Crnomerec" end up
		// as one suggestion instead of two.
		key := target.ID + "\x00" + nameKey(w.Name)
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], assigned{way: w, cityID: target.ID})
	}

	rows := make([]model.Street, 0, len(order))
	cities := map[string]bool{}
	for _, key := range order {
		members := groups[key]
		cityID := members[0].cityID
		cities[cityID] = true

		// Union ways that are close enough to be the same street.
		parent := make([]int, len(members))
		for i := range parent {
			parent[i] = i
		}
		var find func(int) int
		find = func(i int) int {
			for parent[i] != i {
				parent[i] = parent[parent[i]]
				i = parent[i]
			}
			return i
		}
		union := func(a, b int) {
			ra, rb := find(a), find(b)
			if ra != rb {
				parent[rb] = ra
			}
		}
		for i := range members {
			for j := i + 1; j < len(members); j++ {
				if distanceM(members[i].way.Lat, members[i].way.Lon, members[j].way.Lat, members[j].way.Lon) <= clusterM {
					union(i, j)
				}
			}
		}

		components := map[int][]int{}
		for i := range members {
			root := find(i)
			components[root] = append(components[root], i)
		}

		streets := make([]*street, 0, len(components))
		for _, idxs := range components {
			s := &street{cityID: cityID, name: strings.TrimSpace(members[idxs[0]].way.Name), key: key}
			for _, i := range idxs {
				s.add(members[i].way)
			}
			streets = append(streets, s)
		}
		stats.mergedPieces += len(members) - len(streets)

		// Stable within the group: order by position, so the ordinal inside the
		// id does not depend on the artifact's way order.
		sort.Slice(streets, func(i, j int) bool {
			if streets[i].lat() != streets[j].lat() {
				return streets[i].lat() < streets[j].lat()
			}
			return streets[i].lon() < streets[j].lon()
		})
		for i, s := range streets {
			rows = append(rows, model.Street{
				ID:           streetID(cityID, key, i),
				CityID:       cityID,
				Name:         s.name,
				Lat:          round6(s.lat()),
				Lon:          round6(s.lon()),
				SegmentCount: s.members,
			})
		}
	}
	stats.cities = len(cities)
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CityID != rows[j].CityID {
			return rows[i].CityID < rows[j].CityID
		}
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].ID < rows[j].ID
	})
	return rows, stats
}

// nearestTarget returns the closest seeded location (city or neighbourhood).
// A linear scan over ~170 rows per way is the whole cost of the load and stays
// well inside a second for the ~80k ways of the artifact.
func nearestTarget(lat, lon float64, targets []model.Location) (*model.Location, float64) {
	var best *model.Location
	bestDist := math.MaxFloat64
	for i := range targets {
		d := distanceM(lat, lon, *targets[i].Lat, *targets[i].Lon)
		if d < bestDist {
			best, bestDist = &targets[i], d
		}
	}
	return best, bestDist
}

// distanceM is the haversine distance in metres — the same function the service
// uses to sanity-check a submitted pin.
func distanceM(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadiusM = 6_371_000.0
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthRadiusM * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// streetID is deterministic in (city, name group, position within that group):
// re-loading the same artifact reuses the same ids, so a listing's `street_id`
// keeps pointing at the street it resolved to.
func streetID(cityID, key string, ordinal int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d", cityID, key, ordinal)))
	return hex.EncodeToString(sum[:16])
}

// nameKey folds a name for grouping only: lower-case, collapsed whitespace and
// the diacritics a Croatian keyboard makes optional. The matching form stored in
// Postgres is `unaccent(lower(name))`, computed by the database.
var diacritics = strings.NewReplacer(
	"č", "c", "ć", "c", "ž", "z", "š", "s", "đ", "d",
	"Č", "c", "Ć", "c", "Ž", "z", "Š", "s", "Đ", "d",
)

func nameKey(name string) string {
	return strings.Join(strings.Fields(diacritics.Replace(strings.ToLower(name))), " ")
}

func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func readStreets(path string) ([]streetWay, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	var out []streetWay
	scanner := bufio.NewScanner(zr)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var w streetWay
		if err := json.Unmarshal([]byte(line), &w); err != nil {
			return nil, fmt.Errorf("line %d: %w", len(out)+1, err)
		}
		if w.Name != "" {
			out = append(out, w)
		}
	}
	return out, scanner.Err()
}

// printSamples shows the load landed where it should: the biggest cities by
// street count, and a few well-known lookups with their coordinates.
func printSamples(ctx context.Context, repo *repository.PostgresRepository, rows []model.Street) {
	perCity := map[string]int{}
	for _, r := range rows {
		perCity[r.CityID]++
	}
	type kv struct {
		id string
		n  int
	}
	top := make([]kv, 0, len(perCity))
	for id, n := range perCity {
		top = append(top, kv{id, n})
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].n != top[j].n {
			return top[i].n > top[j].n
		}
		return top[i].id < top[j].id
	})
	fmt.Println("cities with the most streets:")
	for i, c := range top {
		if i == 8 {
			break
		}
		fmt.Printf("  %-28s %5d\n", c.id, c.n)
	}
	for _, probe := range []struct{ city, q string }{
		{"hr-21-zagreb", "ilic"},
		{"hr-17-split", "riva"},
		{"hr-14-osijek", "gupca"},
	} {
		got, err := repo.SearchStreets(ctx, probe.city, probe.q, 3)
		if err != nil {
			fmt.Printf("  probe %s/%q failed: %v\n", probe.city, probe.q, err)
			continue
		}
		for _, s := range got {
			fmt.Printf("  %s %q → %s (%.5f, %.5f, %d segments)\n", probe.city, probe.q, s.Name, s.Lat, s.Lon, s.SegmentCount)
		}
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
