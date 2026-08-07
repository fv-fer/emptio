// Package service holds the listings business logic: validation, status flow,
// and event publishing (publish-after-commit, failures logged not fatal).
package service

import (
	"context"
	"log/slog"
	"net/url"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

type Repository interface {
	CreateListing(ctx context.Context, l *model.Listing) error
	GetByID(ctx context.Context, id string) (*model.Listing, error)
	List(ctx context.Context, locationID, categoryID string) ([]model.Listing, error)
	Update(ctx context.Context, l *model.Listing) error
	SetStatus(ctx context.Context, id, status string) error
	ListCategories(ctx context.Context) ([]model.Category, error)
	ListCities(ctx context.Context) ([]model.Location, error)
	ListNeighbourhoods(ctx context.Context, parentID string) ([]model.Location, error)
	LocationExists(ctx context.Context, id string) (bool, error)
}

type Publisher interface {
	PublishCreated(ctx context.Context, evt model.ListingEvent) error
	PublishUpdated(ctx context.Context, evt model.ListingEvent) error
	PublishStatusChanged(ctx context.Context, evt model.ListingEvent) error
}

type Service struct {
	repo   Repository
	pub    Publisher
	logger *slog.Logger
}

func New(repo Repository, pub Publisher, logger *slog.Logger) *Service {
	return &Service{repo: repo, pub: pub, logger: logger}
}

func (s *Service) Create(ctx context.Context, sellerID, title, description string, priceCents int64, categoryID, locationID string, attributes map[string]string, imageURLs []string) (*model.Listing, error) {
	if err := validate(title, priceCents, categoryID, locationID); err != nil {
		return nil, err
	}
	if err := s.validateLocation(ctx, locationID); err != nil {
		return nil, err
	}
	if err := validateImageURLs(imageURLs); err != nil {
		return nil, err
	}
	if attributes == nil {
		attributes = map[string]string{}
	}
	if imageURLs == nil {
		imageURLs = []string{}
	}
	now := time.Now().UTC()
	l := &model.Listing{
		ID:          idgen.NewID(),
		SellerID:    sellerID,
		Title:       title,
		Description: description,
		PriceCents:  priceCents,
		CategoryID:  categoryID,
		LocationID:  locationID,
		Attributes:  attributes,
		ImageURLs:   imageURLs,
		Status:      model.StatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreateListing(ctx, l); err != nil {
		return nil, err
	}
	// Display fields (category_name/location_name/lat/lon) come from the JOIN read-back.
	created, err := s.repo.GetByID(ctx, l.ID)
	if err != nil {
		return nil, err
	}
	if created == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publish(ctx, "created", created)
	return created, nil
}

func (s *Service) Get(ctx context.Context, id string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	return l, nil
}

func (s *Service) List(ctx context.Context, locationID, categoryID string) ([]model.Listing, error) {
	return s.repo.List(ctx, locationID, categoryID)
}

func (s *Service) Update(ctx context.Context, userID, id, title, description string, priceCents int64, categoryID, locationID string, attributes map[string]string, imageURLs []string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if l.SellerID != userID {
		return nil, sharederrors.ErrNotFound
	}
	if err := validate(title, priceCents, categoryID, locationID); err != nil {
		return nil, err
	}
	if err := s.validateLocation(ctx, locationID); err != nil {
		return nil, err
	}
	if err := validateImageURLs(imageURLs); err != nil {
		return nil, err
	}
	if attributes == nil {
		attributes = map[string]string{}
	}
	if imageURLs == nil {
		imageURLs = []string{}
	}
	l.Title, l.Description = title, description
	l.PriceCents, l.CategoryID, l.LocationID = priceCents, categoryID, locationID
	l.Attributes = attributes
	l.ImageURLs = imageURLs
	l.UpdatedAt = time.Now().UTC()
	if err := s.repo.Update(ctx, l); err != nil {
		return nil, err
	}
	updated, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publish(ctx, "updated", updated)
	return updated, nil
}

func (s *Service) SetStatus(ctx context.Context, userID, id, status string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if l.SellerID != userID {
		return nil, sharederrors.ErrNotFound
	}
	if status != model.StatusSold && status != model.StatusArchived {
		return nil, sharederrors.ErrInvalidInput("status must be sold or archived")
	}
	if !validTransition(l.Status, status) {
		return nil, sharederrors.ErrConflict
	}
	if err := s.repo.SetStatus(ctx, id, status); err != nil {
		return nil, err
	}
	updated, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publish(ctx, "status_changed", updated)
	return updated, nil
}

func (s *Service) ListCategories(ctx context.Context) ([]model.Category, error) {
	return s.repo.ListCategories(ctx)
}

func (s *Service) ListCities(ctx context.Context) ([]model.Location, error) {
	return s.repo.ListCities(ctx)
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

// publish emits the event. Publish failures are logged, not fatal. lat/lon on
// the event come from the listing read-back (resolved via the JOIN).
func (s *Service) publish(ctx context.Context, typ string, l *model.Listing) {
	evt := toEvent(typ, *l)
	var err error
	switch typ {
	case "created":
		err = s.pub.PublishCreated(ctx, evt)
	case "updated":
		err = s.pub.PublishUpdated(ctx, evt)
	case "status_changed":
		err = s.pub.PublishStatusChanged(ctx, evt)
	}
	if err != nil {
		s.logger.Error("publish listings."+typ, "error", err, "id", l.ID)
	}
}

// validTransition enforces active→sold→archived; archived is terminal.
func validTransition(from, to string) bool {
	switch from {
	case model.StatusActive:
		return to == model.StatusSold || to == model.StatusArchived
	case model.StatusSold:
		return to == model.StatusArchived
	default: // archived is terminal
		return false
	}
}

func validate(title string, priceCents int64, categoryID, locationID string) error {
	if title == "" {
		return sharederrors.ErrInvalidInput("title is required")
	}
	if priceCents <= 0 {
		return sharederrors.ErrInvalidInput("price_cents must be positive")
	}
	if categoryID == "" {
		return sharederrors.ErrInvalidInput("category_id is required")
	}
	if locationID == "" {
		return sharederrors.ErrInvalidInput("location_id is required")
	}
	return nil
}

// validateImageURLs rejects entries that are not absolute http(s) URLs.
func validateImageURLs(imageURLs []string) error {
	for _, u := range imageURLs {
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return sharederrors.ErrInvalidInput("image_urls must be valid http(s) URLs")
		}
	}
	return nil
}

func toEvent(typ string, l model.Listing) model.ListingEvent {
	return model.ListingEvent{
		Type: typ, ID: l.ID, SellerID: l.SellerID, Title: l.Title, Description: l.Description,
		PriceCents: l.PriceCents, CategoryID: l.CategoryID, LocationID: l.LocationID,
		Lat: l.Lat, Lon: l.Lon, Attributes: l.Attributes, Status: l.Status,
		CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
	}
}
