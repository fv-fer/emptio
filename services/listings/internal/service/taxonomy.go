package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func (s *Service) ListCategories(ctx context.Context) ([]model.Category, error) {
	return s.repo.ListCategories(ctx)
}

func (s *Service) ListCities(ctx context.Context) ([]model.Location, error) {
	return s.repo.ListCities(ctx)
}

// ListCounties returns the county rows (first level of the location drill).
func (s *Service) ListCounties(ctx context.Context) ([]model.Location, error) {
	return s.repo.ListCounties(ctx)
}

// ListNeighbourhoods returns the children of a location (a city's
// neighbourhoods); unknown parents yield ErrNotFound so the API can answer 404.
func (s *Service) ListNeighbourhoods(ctx context.Context, parentID string) ([]model.Location, error) {
	exists, err := s.repo.LocationExists(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	return s.repo.ListNeighbourhoods(ctx, parentID)
}

// validateLocation rejects an unknown location_id (neither a city nor a
// neighbourhood in the unified locations table).
func (s *Service) validateLocation(ctx context.Context, locationID string) error {
	exists, err := s.repo.LocationExists(ctx, locationID)
	if err != nil {
		return err
	}
	if !exists {
		return sharederrors.ErrInvalidInput("unknown location_id")
	}
	return nil
}

// validateCategory rejects an unknown category_id and validates the listing's
// attributes against the category's resolved (inherited) schema: required attributes
// present, unknown keys rejected, values type-checked. A category with no registered
// schema accepts any attributes — backwards compatible with pre-schema listings.
func (s *Service) validateCategory(ctx context.Context, categoryID string, attributes map[string]string) error {
	exists, err := s.repo.CategoryExists(ctx, categoryID)
	if err != nil {
		return err
	}
	if !exists {
		return sharederrors.ErrInvalidInput("unknown category_id")
	}
	defs, err := s.repo.GetCategoryAttributes(ctx, categoryID)
	if err != nil {
		return err
	}
	if len(defs) == 0 {
		return nil // no schema registered for this category
	}

	if attributes == nil {
		attributes = map[string]string{}
	}
	byKey := make(map[string]model.AttributeDef, len(defs))
	for _, d := range defs {
		byKey[d.Key] = d
	}

	var missing []string
	for _, d := range defs {
		if !d.Required {
			continue
		}
		if v, ok := attributes[d.Key]; !ok || v == "" {
			missing = append(missing, d.Key)
		}
	}
	if len(missing) > 0 {
		return sharederrors.ErrInvalidInput("missing required attributes: " + strings.Join(missing, ", "))
	}

	var unknown []string
	for k := range attributes {
		if _, ok := byKey[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		return sharederrors.ErrInvalidInput("unknown attributes: " + strings.Join(unknown, ", "))
	}

	for k, v := range attributes {
		if err := validateAttrValue(byKey[k].Type, v, byKey[k].Values); err != nil {
			return sharederrors.ErrInvalidInput(fmt.Sprintf("attribute %q: %v", k, err))
		}
	}
	return nil
}

// validateAttrValue checks a string value against the declared attribute type. When
// values is non-empty the value must be one of the allowed set (e.g. gearbox ∈
// {Ručni, Automatski, Poluautomatski}).
func validateAttrValue(t model.AttributeType, v string, values []string) error {
	switch t {
	case model.AttrTypeNumber:
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return fmt.Errorf("must be a number")
		}
	case model.AttrTypeBoolean:
		if v != "true" && v != "false" {
			return fmt.Errorf("must be true or false")
		}
	case model.AttrTypeString:
		if len(values) > 0 {
			for _, allowed := range values {
				if v == allowed {
					return nil
				}
			}
			return fmt.Errorf("must be one of: %s", strings.Join(values, ", "))
		}
		// any non-empty string is fine
	default:
		return fmt.Errorf("unknown attribute type %q", t)
	}
	return nil
}

// CategoryAttributes returns the resolved (inherited) attribute schema for a
// category. Unknown categories yield ErrNotFound.
func (s *Service) CategoryAttributes(ctx context.Context, categoryID string) ([]model.AttributeDef, error) {
	exists, err := s.repo.CategoryExists(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	defs, err := s.repo.GetCategoryAttributes(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if defs == nil {
		defs = []model.AttributeDef{}
	}
	return defs, nil
}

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
