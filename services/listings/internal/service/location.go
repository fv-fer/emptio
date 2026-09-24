package service

import (
	"context"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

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
