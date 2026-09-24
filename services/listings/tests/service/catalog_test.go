package service_test

import (
	"context"
	"errors"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestManufacturerModelsScopedToCategory(t *testing.T) {
	repo := &mockRepo{
		vehicleModels: []model.VehicleModel{
			{ID: 1, CategoryID: "cars", ManufacturerID: 9, Name: "Corolla"},
			{ID: 2, CategoryID: "cars", ManufacturerID: 9, Name: "Yaris"},
		},
	}
	svc := newSvc(repo, &mockPub{})

	ms, err := svc.ManufacturerModels(context.Background(), "cars", 9)
	if err != nil {
		t.Fatalf("manufacturer models: %v", err)
	}
	if len(ms) != 2 || ms[0].Name != "Corolla" {
		t.Fatalf("models = %+v", ms)
	}
	if repo.gotCategoryID != "cars" || repo.gotManufacturerID != 9 {
		t.Fatalf("repo called with category=%q manufacturer=%d", repo.gotCategoryID, repo.gotManufacturerID)
	}
}

func TestManufacturerModelsUnknownCategoryOrManufacturer(t *testing.T) {
	svc := newSvc(&mockRepo{catExists: ptr(false)}, &mockPub{})
	if _, err := svc.ManufacturerModels(context.Background(), "nope", 1); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("unknown category: expected ErrNotFound, got %v", err)
	}

	svc = newSvc(&mockRepo{manufacturerExists: ptr(false)}, &mockPub{})
	if _, err := svc.ManufacturerModels(context.Background(), "cars", 999); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("unknown manufacturer: expected ErrNotFound, got %v", err)
	}
}

func TestManufacturerModelsEmptyListNotNil(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{}) // known category/manufacturer, no rows
	ms, err := svc.ManufacturerModels(context.Background(), "cars", 1)
	if err != nil {
		t.Fatalf("manufacturer models: %v", err)
	}
	if ms == nil {
		t.Fatal("models must be an empty slice, not nil")
	}
}
