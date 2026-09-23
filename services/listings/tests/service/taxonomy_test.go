package service_test

import (
	"context"
	"testing"

	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestListCategories(t *testing.T) {
	repo := &mockRepo{categories: []model.Category{{ID: "vehicles", Name: "Vehicles"}, {ID: "bikes", Name: "Bikes", ParentID: ptr("vehicles")}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListCategories(context.Background())
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	if len(got) != 2 || got[0].ID != "vehicles" {
		t.Fatalf("got %+v", got)
	}
}
