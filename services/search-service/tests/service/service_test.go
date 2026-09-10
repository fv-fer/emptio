package service_test

import (
	"context"
	"testing"
	"time"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
)

func TestNew(t *testing.T) {
	svc := service.New(sharedsearch.New("http://localhost:7700", "test-key"), taxonomy.NewStore(), nil, nil)
	if svc == nil {
		t.Fatal("expected non-nil service")
	}
}

func TestSearchDelegatesToClient(t *testing.T) {
	// The client is concrete; against an unreachable host Search must surface
	// an error (rather than panic), which proves delegation happens.
	svc := service.New(sharedsearch.New("http://127.0.0.1:1", "test-key"), taxonomy.NewStore(), nil, nil)
	_, _, err := svc.Search(context.Background(), "bike", sharedsearch.Filters{})
	if err == nil {
		t.Fatal("expected error from unreachable meilisearch host")
	}
}

// indexerSearcher is a fake implementing both the query surface and the
// views-indexer surface, so service.New wires the increment path.
type indexerSearcher struct {
	increments []string // "index:id"
}

func (f *indexerSearcher) SearchIndexes(context.Context, []string, string, sharedsearch.Filters, map[string][]string) ([]map[string]any, int64, error) {
	return nil, 0, nil
}

func (f *indexerSearcher) IncrementViews(_ context.Context, index, id string) error {
	f.increments = append(f.increments, index+":"+id)
	return nil
}

func TestRecordViewIncrementsIndexViews(t *testing.T) {
	store := taxonomy.NewStore()
	store.Apply([]taxonomy.Category{
		{ID: "vehicles", Name: "Vehicles"},
		{ID: "cars", Name: "Cars", ParentID: ptr("vehicles")},
	}, nil)
	idx := &indexerSearcher{}
	svc := service.New(idx, store, nil, nil)
	if err := svc.RecordView(context.Background(), "user-1", "lst-1", "cars", "loc-1", nil, time.Now()); err != nil {
		t.Fatalf("record view: %v", err)
	}
	if len(idx.increments) != 1 || idx.increments[0] != "listings_vehicles:lst-1" {
		t.Fatalf("increments = %v, want [listings_vehicles:lst-1]", idx.increments)
	}
}

func TestRecordViewSkipsUnknownCategoryIndex(t *testing.T) {
	idx := &indexerSearcher{}
	svc := service.New(idx, taxonomy.NewStore(), nil, nil)
	if err := svc.RecordView(context.Background(), "user-1", "lst-1", "nope", "loc-1", nil, time.Now()); err != nil {
		t.Fatalf("record view: %v", err)
	}
	// Unknown category falls back to the legacy index.
	if len(idx.increments) != 1 || idx.increments[0] != "listings:lst-1" {
		t.Fatalf("increments = %v, want [listings:lst-1]", idx.increments)
	}
}

func ptr[T any](v T) *T { return &v }
