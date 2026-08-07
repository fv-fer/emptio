package model_test

import (
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestStatusConstants(t *testing.T) {
	if model.StatusActive != "active" {
		t.Fatalf("StatusActive = %q, want active", model.StatusActive)
	}
	if model.StatusSold != "sold" {
		t.Fatalf("StatusSold = %q, want sold", model.StatusSold)
	}
	if model.StatusArchived != "archived" {
		t.Fatalf("StatusArchived = %q, want archived", model.StatusArchived)
	}
}

func TestListingFields(t *testing.T) {
	now := time.Now().UTC()
	l := model.Listing{
		ID:          "lst-1",
		SellerID:    "user-1",
		Title:       "Road bike",
		Description: "Lightweight",
		CategoryID:  "vehicles",
		LocationID:  "gornji-grad",
		PriceCents:  150000,
		Attributes:  map[string]string{"brand": "cannondale"},
		ImageURLs:   []string{"https://example.com/a.jpg"},
		Status:      model.StatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if l.ID != "lst-1" || l.SellerID != "user-1" || l.Title != "Road bike" || l.Description != "Lightweight" {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if l.CategoryID != "vehicles" || l.LocationID != "gornji-grad" {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if l.PriceCents != 150000 {
		t.Fatalf("PriceCents = %d, want 150000", l.PriceCents)
	}
	if l.Attributes["brand"] != "cannondale" {
		t.Fatalf("Attributes = %v", l.Attributes)
	}
	if len(l.ImageURLs) != 1 || l.ImageURLs[0] != "https://example.com/a.jpg" {
		t.Fatalf("ImageURLs = %v", l.ImageURLs)
	}
	if l.Status != model.StatusActive {
		t.Fatalf("Status = %q, want active", l.Status)
	}
	if !l.CreatedAt.Equal(now) || !l.UpdatedAt.Equal(now) {
		t.Fatalf("timestamps: %+v", l)
	}
}

func TestListingEventFields(t *testing.T) {
	now := time.Now().UTC()
	evt := model.ListingEvent{
		Type:        "created",
		ID:          "lst-1",
		SellerID:    "user-1",
		Title:       "Road bike",
		Description: "Lightweight",
		CategoryID:  "vehicles",
		LocationID:  "gornji-grad",
		PriceCents:  150000,
		Status:      model.StatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if evt.Type != "created" || evt.ID != "lst-1" || evt.SellerID != "user-1" {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if evt.Title != "Road bike" || evt.Description != "Lightweight" {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if evt.CategoryID != "vehicles" || evt.LocationID != "gornji-grad" || evt.PriceCents != 150000 {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if evt.Status != model.StatusActive || !evt.CreatedAt.Equal(now) || !evt.UpdatedAt.Equal(now) {
		t.Fatalf("unexpected event: %+v", evt)
	}
}

func TestTaxonomyTypes(t *testing.T) {
	parent := "electronics"
	c := model.Category{ID: "phones", Name: "Phones", ParentID: &parent}
	if c.ID != "phones" || c.Name != "Phones" || c.ParentID == nil || *c.ParentID != "electronics" {
		t.Fatalf("unexpected category: %+v", c)
	}
	lat, lon := 45.5549, 18.6955
	city := model.Location{ID: "osijek", Type: model.LocationTypeCity, Name: "Osijek", Lat: &lat, Lon: &lon}
	if city.Type != model.LocationTypeCity || city.Lat == nil || *city.Lat != 45.5549 || *city.Lon != 18.6955 {
		t.Fatalf("unexpected city: %+v", city)
	}
	nlat, nlon := 45.562, 18.684
	n := model.Location{ID: "gornji-grad", Type: model.LocationTypeNeighbourhood, Name: "Gornji grad", ParentID: &parent, Lat: &nlat, Lon: &nlon}
	if n.Type != model.LocationTypeNeighbourhood || n.ParentID == nil || *n.ParentID != "electronics" || n.Name != "Gornji grad" {
		t.Fatalf("unexpected neighbourhood: %+v", n)
	}
	if model.LocationTypeCity != "city" || model.LocationTypeNeighbourhood != "neighbourhood" {
		t.Fatalf("unexpected location type constants")
	}
}
