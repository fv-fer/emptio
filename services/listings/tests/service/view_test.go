package service_test

import (
	"context"
	"errors"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestViewPublishesEvent(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusActive,
		CategoryID: "vehicles", LocationID: "osijek",
	}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if err := svc.View(context.Background(), "viewer-1", "lst-1"); err != nil {
		t.Fatalf("view: %v", err)
	}
	if len(pub.viewedEvents) != 1 {
		t.Fatalf("viewed events = %d, want 1", len(pub.viewedEvents))
	}
	evt := pub.viewedEvents[0]
	if evt.UserID != "viewer-1" || evt.ListingID != "lst-1" || evt.CategoryID != "vehicles" || evt.LocationID != "osijek" {
		t.Fatalf("event = %+v", evt)
	}
	if evt.ViewedAt.IsZero() {
		t.Fatal("viewed_at must be set")
	}
}

func TestViewUnknownListing(t *testing.T) {
	repo := &mockRepo{} // nil listing → ErrNotFound
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if err := svc.View(context.Background(), "viewer-1", "nope"); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if len(pub.viewedEvents) != 0 {
		t.Fatal("no event must be published for an unknown listing")
	}
}

func TestViewPublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, CategoryID: "vehicles", LocationID: "osijek"}}
	pub := &mockPub{err: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	if err := svc.View(context.Background(), "viewer-1", "lst-1"); err != nil {
		t.Fatalf("view must succeed despite publish failure, got %v", err)
	}
}
