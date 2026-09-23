package service

import (
	"context"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// CategoryManufacturers returns the vehicle-catalog manufacturers offered for a
// category. Unknown categories yield ErrNotFound; a known category without a mapping
// yields an empty list.
func (s *Service) CategoryManufacturers(ctx context.Context, categoryID string) ([]model.Manufacturer, error) {
	exists, err := s.repo.CategoryExists(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	ms, err := s.repo.ListCategoryManufacturers(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if ms == nil {
		ms = []model.Manufacturer{}
	}
	return ms, nil
}

// ManufacturerModels returns the models of a manufacturer within one category — a
// manufacturer can span several (Apple makes phones AND laptops), so model lists are
// scoped by category. Unknown categories or manufacturers yield ErrNotFound.
func (s *Service) ManufacturerModels(ctx context.Context, categoryID string, manufacturerID int64) ([]model.VehicleModel, error) {
	exists, err := s.repo.CategoryExists(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	exists, err = s.repo.ManufacturerExists(ctx, manufacturerID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	ms, err := s.repo.ListManufacturerModels(ctx, categoryID, manufacturerID)
	if err != nil {
		return nil, err
	}
	if ms == nil {
		ms = []model.VehicleModel{}
	}
	return ms, nil
}

// ModelEngines returns the engine variants of a model. Unknown models yield
// ErrNotFound.
func (s *Service) ModelEngines(ctx context.Context, modelID int64) ([]model.VehicleEngine, error) {
	exists, err := s.repo.ModelExists(ctx, modelID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	es, err := s.repo.ListModelEngines(ctx, modelID)
	if err != nil {
		return nil, err
	}
	if es == nil {
		es = []model.VehicleEngine{}
	}
	return es, nil
}
