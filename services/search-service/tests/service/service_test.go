package service_test

import (
	"context"
	"testing"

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
