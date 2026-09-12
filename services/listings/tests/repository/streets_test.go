package repository_test

import (
	"context"
	"testing"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
)

// streetsTestRepo returns a repository whose streets table is empty.
//
// ReplaceStreets converges the table to exactly the rows it is given (that is
// the loader's contract: everything not in the artifact is pruned), so running
// these tests against a database that already holds a real load would wipe it.
// They therefore skip instead of destroying data.
func streetsTestRepo(t *testing.T) *repository.PostgresRepository {
	t.Helper()
	repo := newTestRepo(t)
	ctx := context.Background()
	n, err := repo.CountStreets(ctx)
	if err != nil {
		t.Fatalf("count streets: %v", err)
	}
	if n > 0 {
		t.Skipf("streets table already holds %d rows (a real `make load-streets` load) — run repository tests against a scratch database", n)
	}
	t.Cleanup(func() {
		// Leave the scratch table empty for the next test in this package.
		if _, _, err := repo.ReplaceStreets(context.Background(), nil); err != nil {
			t.Logf("cleanup streets: %v", err)
		}
	})
	return repo
}

func TestReplaceStreetsConvergesAndNormalizes(t *testing.T) {
	repo := streetsTestRepo(t)
	ctx := context.Background()
	rows := []model.Street{
		{ID: "test-st-a", CityID: "zagreb", Name: "Črnomerec", Lat: 45.81, Lon: 15.92, SegmentCount: 3},
		{ID: "test-st-b", CityID: "zagreb", Name: "Ilica", Lat: 45.81, Lon: 15.93, SegmentCount: 12},
		{ID: "test-st-c", CityID: "osijek", Name: "Ulica Matije Gupca", Lat: 45.55, Lon: 18.69, SegmentCount: 2},
	}

	loaded, pruned, err := repo.ReplaceStreets(ctx, rows)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded != 3 || pruned != 0 {
		t.Fatalf("first load: loaded=%d pruned=%d, want 3/0", loaded, pruned)
	}

	// Idempotent: the same input changes nothing.
	loaded, pruned, err = repo.ReplaceStreets(ctx, rows)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded != 3 || pruned != 0 {
		t.Fatalf("reload: loaded=%d pruned=%d, want 3/0", loaded, pruned)
	}

	// Convergent: a row missing from the input is pruned.
	loaded, pruned, err = repo.ReplaceStreets(ctx, rows[:2])
	if err != nil {
		t.Fatalf("converge: %v", err)
	}
	if loaded != 2 || pruned != 1 {
		t.Fatalf("converge: loaded=%d pruned=%d, want 2/1", loaded, pruned)
	}
	if n, err := repo.CountStreets(ctx); err != nil || n != 2 {
		t.Fatalf("count after converge: n=%d err=%v, want 2", n, err)
	}

	// name_norm is computed by the database, so the diacritics Croatian sellers
	// routinely omit still match.
	got, err := repo.SearchStreets(ctx, "zagreb", "crnomerec", 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) != 1 || got[0].Name != "Črnomerec" {
		t.Fatalf("unaccented lookup failed: %+v", got)
	}
	if got[0].NameNorm != "crnomerec" {
		t.Fatalf("name_norm = %q, want %q", got[0].NameNorm, "crnomerec")
	}
}

func TestSearchStreetsRanksScopesAndWidensToNeighbourhoods(t *testing.T) {
	repo := streetsTestRepo(t)
	ctx := context.Background()
	rows := []model.Street{
		{ID: "test-st-ilica", CityID: "zagreb", Name: "Ilica", Lat: 45.81, Lon: 15.92, SegmentCount: 20},
		{ID: "test-st-ilica2", CityID: "zagreb", Name: "Ilica II", Lat: 45.82, Lon: 15.93, SegmentCount: 5},
		{ID: "test-st-stara", CityID: "zagreb", Name: "Stara Ilica", Lat: 45.83, Lon: 15.94, SegmentCount: 9},
		// Inside a Zagreb neighbourhood: must still be found when the seller
		// picked only the city (the query widens to the city's children).
		{ID: "test-st-hood", CityID: "centar", Name: "Ilica iz Centra", Lat: 45.8131, Lon: 15.9775, SegmentCount: 4},
		{ID: "test-st-other", CityID: "osijek", Name: "Ilica", Lat: 45.55, Lon: 18.69, SegmentCount: 50},
	}
	if _, _, err := repo.ReplaceStreets(ctx, rows); err != nil {
		t.Fatalf("load: %v", err)
	}

	got, err := repo.SearchStreets(ctx, "zagreb", "ilica", 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("expected suggestions")
	}
	if got[0].Name != "Ilica" {
		t.Fatalf("exact match must rank first, got %q", got[0].Name)
	}
	names := map[string]bool{}
	for _, s := range got {
		names[s.Name] = true
	}
	if names["Ilica iz Centra"] != true {
		t.Fatalf("a street bucketed to a neighbourhood must be suggested for its city: %+v", got)
	}
	if names["Stara Ilica"] != true {
		t.Fatalf("substring match missing: %+v", got)
	}
	for _, s := range got {
		if s.CityID == "osijek" {
			t.Fatalf("another city's street leaked into the scope: %+v", s)
		}
	}

	// Ranking detail: the prefix matches ("Ilica", "Ilica II") precede the
	// substring match ("Stara Ilica").
	if got[1].Name != "Ilica II" {
		t.Fatalf("prefix matches must precede substring matches, got %q second", got[1].Name)
	}
	if got[len(got)-1].Name != "Stara Ilica" {
		t.Fatalf("substring match must rank last, got %q", got[len(got)-1].Name)
	}

	// Matching is substring-based on purpose (predictable, index-friendly):
	// "Ulica Ilice" is a different street from "Ilica" and is not suggested for
	// it. Typo tolerance would come from a similarity threshold (P2.6).
	if _, _, err := repo.ReplaceStreets(ctx, append(rows,
		model.Street{ID: "test-st-ilice", CityID: "zagreb", Name: "Ulica Ilice", Lat: 45.84, Lon: 15.95, SegmentCount: 3})); err != nil {
		t.Fatalf("load second: %v", err)
	}
	got, err = repo.SearchStreets(ctx, "zagreb", "ilica", 10)
	if err != nil {
		t.Fatalf("search second: %v", err)
	}
	for _, s := range got {
		if s.Name == "Ulica Ilice" {
			t.Fatalf("substring matching is deliberate: %q should not match %q", s.Name, "ilica")
		}
	}

	if none, err := repo.SearchStreets(ctx, "zagreb", "zzzzz", 10); err != nil || len(none) != 0 {
		t.Fatalf("no-match query: %+v err=%v", none, err)
	}
}
