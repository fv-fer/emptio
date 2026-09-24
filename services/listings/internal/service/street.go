package service

import (
	"context"
	"strings"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// Streets suggests street names for the sell page's autocomplete, scoped to the
// location the seller picked. A neighbourhood resolves to its parent city, while a
// county or the country has no street scope at all — both return an empty list
// rather than an error, since the seller can always type their own text and drag
// the pin.
func (s *Service) Streets(ctx context.Context, locationID, q string, limit int) ([]model.Street, error) {
	q = strings.TrimSpace(q)
	if len([]rune(q)) < minStreetQueryLen {
		return []model.Street{}, nil
	}
	loc, err := s.repo.LocationByID(ctx, locationID)
	if err != nil {
		return nil, err
	}
	if loc == nil {
		return nil, sharederrors.ErrInvalidInput("unknown location_id")
	}
	cityID := loc.ID
	if loc.Type == model.LocationTypeNeighbourhood {
		if loc.ParentID == nil {
			return []model.Street{}, nil
		}
		cityID = *loc.ParentID
	} else if loc.Type != model.LocationTypeCity {
		// County/country: no streets are bucketed there.
		return []model.Street{}, nil
	}
	streets, err := s.repo.SearchStreets(ctx, cityID, q, limit)
	if err != nil {
		return nil, err
	}
	if streets == nil {
		streets = []model.Street{}
	}
	return streets, nil
}

// validateStreet trims the optional street and rejects overlong input. Empty
// (missing or whitespace-only) is valid and means "not set".
func validateStreet(street string) error {
	street = strings.TrimSpace(street)
	if len(street) > maxStreetLen {
		return sharederrors.ErrInvalidInput("street must be at most 120 characters")
	}
	return nil
}
