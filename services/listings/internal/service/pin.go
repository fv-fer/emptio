package service

import (
	"context"
	"math"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// validatePin checks a submitted pin: finite, inside Croatia's sanity box,
// carrying a known source, and not absurdly far from the listing's location.
func (s *Service) validatePin(ctx context.Context, pin *model.Pin, locationID string) error {
	if pin == nil {
		return nil
	}
	if math.IsNaN(pin.Lat) || math.IsInf(pin.Lat, 0) || math.IsNaN(pin.Lon) || math.IsInf(pin.Lon, 0) {
		return sharederrors.ErrInvalidInput("pin_lat/pin_lon must be finite numbers")
	}
	if !model.PinInSanityBox(pin.Lat, pin.Lon) {
		return sharederrors.ErrInvalidInput("pin_lat/pin_lon are outside the supported area")
	}
	if pin.Source != model.PinSourceSeller && pin.Source != model.PinSourceStreet {
		return sharederrors.ErrInvalidInput("pin_source must be seller or street")
	}
	loc, err := s.repo.LocationByID(ctx, locationID)
	if err != nil {
		return err
	}
	if loc == nil || loc.Lat == nil || loc.Lon == nil {
		return nil
	}
	if model.DistanceM(*loc.Lat, *loc.Lon, pin.Lat, pin.Lon) > maxPinDistanceM {
		return sharederrors.ErrInvalidInput("pin is too far from the listing's location")
	}
	return nil
}

// applyPin copies a validated pin onto the writable listing fields. A nil pin
// clears them, which is how "back to the suggested location" works: the stored
// columns go back to NULL, so `pin_source IS NULL` stays the one unambiguous test
// for "this listing has no pin".
func applyPin(l *model.Listing, pin *model.Pin) {
	if pin == nil {
		l.PinLat, l.PinLon, l.PinSourceStored = nil, nil, ""
		return
	}
	lat, lon := pin.Lat, pin.Lon
	l.PinLat, l.PinLon, l.PinSourceStored = &lat, &lon, pin.Source
}
