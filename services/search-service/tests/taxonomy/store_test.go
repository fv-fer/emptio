package taxonomy_test

import (
	"testing"

	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
)

func ptr[T any](v T) *T { return &v }

func TestStoreInheritanceResolvedPerCategory(t *testing.T) {
	s := taxonomy.NewStore()
	s.Apply([]taxonomy.Category{
		{ID: "vehicles", Name: "Vehicles"},
		{ID: "cars", Name: "Cars", ParentID: ptr("vehicles"), Attributes: []taxonomy.AttrDef{
			{Key: "mileage_km", Label: "Mileage", Type: taxonomy.TypeNumber, Required: true, Searchable: true},
		}},
		{ID: "bikes", Name: "Bikes", ParentID: ptr("vehicles"), Attributes: []taxonomy.AttrDef{
			{Key: "wheel_size_inch", Label: "Wheel", Type: taxonomy.TypeNumber, Searchable: true},
		}},
	})

	if got := s.RootOf("cars"); got != "vehicles" {
		t.Fatalf("RootOf(cars) = %q, want vehicles", got)
	}
	if got := s.RootOf("bikes"); got != "vehicles" {
		t.Fatalf("RootOf(bikes) = %q, want vehicles", got)
	}
	if got := s.RootOf("vehicles"); got != "vehicles" {
		t.Fatalf("RootOf(vehicles) = %q, want vehicles", got)
	}
	if got := s.RootOf("nope"); got != "" {
		t.Fatalf("RootOf(nope) = %q, want empty", got)
	}

	// Subtree union: vehicles root sees both children's searchable keys.
	keys := s.SearchableKeys("vehicles")
	if len(keys) != 2 || keys[0] != "mileage_km" || keys[1] != "wheel_size_inch" {
		t.Fatalf("SearchableKeys(vehicles) = %v", keys)
	}
}

func TestStoreChildOverridesParentAttr(t *testing.T) {
	s := taxonomy.NewStore()
	s.Apply([]taxonomy.Category{
		{ID: "root", Name: "Root", Attributes: []taxonomy.AttrDef{
			{Key: "material", Label: "Material", Type: taxonomy.TypeString, Searchable: true},
		}},
		{ID: "child", Name: "Child", ParentID: ptr("root"), Attributes: []taxonomy.AttrDef{
			{Key: "material", Label: "Material (override)", Type: taxonomy.TypeString, Required: true},
		}},
	})

	got := s.Schema("child")
	if len(got) != 1 || got[0].Label != "Material (override)" || !got[0].Required {
		t.Fatalf("child schema must override parent by key: %+v", got)
	}
	gotRoot := s.Schema("root")
	if len(gotRoot) != 1 || gotRoot[0].Label != "Material" {
		t.Fatalf("root schema unchanged: %+v", gotRoot)
	}
}

func TestStoreGrandchildInheritsThroughParent(t *testing.T) {
	s := taxonomy.NewStore()
	s.Apply([]taxonomy.Category{
		{ID: "root", Name: "Root", Attributes: []taxonomy.AttrDef{
			{Key: "brand", Label: "Brand", Type: taxonomy.TypeString, Searchable: true},
		}},
		{ID: "mid", Name: "Mid", ParentID: ptr("root"), Attributes: []taxonomy.AttrDef{
			{Key: "shared", Label: "Shared", Type: taxonomy.TypeNumber, Searchable: true},
		}},
		{ID: "leaf", Name: "Leaf", ParentID: ptr("mid"), Attributes: []taxonomy.AttrDef{
			{Key: "own", Label: "Own", Type: taxonomy.TypeBoolean, Searchable: true},
		}},
	})

	got := s.Schema("leaf")
	byKey := map[string]taxonomy.AttrDef{}
	for _, a := range got {
		byKey[a.Key] = a
	}
	for _, k := range []string{"brand", "shared", "own"} {
		if _, ok := byKey[k]; !ok {
			t.Fatalf("leaf schema missing %s: %+v", k, got)
		}
	}
	if len(got) != 3 {
		t.Fatalf("leaf schema = %+v, want 3 inherited attrs", got)
	}
	if got := s.RootOf("leaf"); got != "root" {
		t.Fatalf("RootOf(leaf) = %q, want root", got)
	}
}

func TestStoreApplyReplacesSnapshot(t *testing.T) {
	s := taxonomy.NewStore()
	s.Apply([]taxonomy.Category{{ID: "old", Name: "Old"}})
	s.Apply([]taxonomy.Category{{ID: "new", Name: "New"}})

	if got := s.RootOf("old"); got != "" {
		t.Fatalf("stale category must vanish after Apply, RootOf(old) = %q", got)
	}
	if got := s.RootOf("new"); got != "new" {
		t.Fatalf("RootOf(new) = %q, want new", got)
	}
	if got := s.Roots(); len(got) != 1 || got[0] != "new" {
		t.Fatalf("Roots = %v, want [new]", got)
	}
}

func TestStoreCardAttrsCuratedAndDerived(t *testing.T) {
	s := taxonomy.NewStore()
	s.Apply([]taxonomy.Category{
		{ID: "root", Name: "Root", Attributes: []taxonomy.AttrDef{
			{Key: "brand", Label: "Brand", Type: taxonomy.TypeString, Searchable: true},
			{Key: "has_warranty", Label: "Warranty", Type: taxonomy.TypeBoolean, Searchable: true},
		}},
		{ID: "cars", Name: "Cars", ParentID: ptr("root"), CardAttrs: []string{"year", "mileage_km", "color"}, Attributes: []taxonomy.AttrDef{
			{Key: "year", Label: "Godište", Type: taxonomy.TypeNumber, Searchable: true},
			{Key: "mileage_km", Label: "Kilometraža", Type: taxonomy.TypeNumber, Searchable: true},
			{Key: "color", Label: "Boja", Type: taxonomy.TypeString, Searchable: true},
		}},
		// No curated card attrs: derived from the resolved (inherited)
		// schema — non-boolean searchable first, booleans as padding.
		{ID: "leaf", Name: "Leaf", ParentID: ptr("root")},
	})

	if got := s.CardAttrs("cars"); len(got) != 3 || got[0] != "year" || got[1] != "mileage_km" || got[2] != "color" {
		t.Fatalf("CardAttrs(cars) = %v, want [year mileage_km color]", got)
	}
	if got := s.CardAttrs("leaf"); len(got) != 2 || got[0] != "brand" || got[1] != "has_warranty" {
		t.Fatalf("CardAttrs(leaf) = %v, want [brand has_warranty] (only two searchable keys exist)", got)
	}
	if got := s.CardAttrs("nope"); len(got) != 0 {
		t.Fatalf("CardAttrs(nope) = %v, want empty", got)
	}
}
