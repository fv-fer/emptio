package service_test

import (
	"context"
	"errors"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestListCities(t *testing.T) {
	lat, lon := 45.5549, 18.6955
	repo := &mockRepo{cities: []model.Location{{ID: "osijek", Type: model.LocationTypeCity, Name: "Osijek", Lat: &lat, Lon: &lon}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListCities(context.Background())
	if err != nil {
		t.Fatalf("list cities: %v", err)
	}
	if len(got) != 1 || got[0].ID != "osijek" {
		t.Fatalf("got %+v", got)
	}
}

func TestListCounties(t *testing.T) {
	lat, lon := 45.70176, 16.23471
	parent := "hr"
	repo := &mockRepo{counties: []model.Location{{ID: "hr-01", Type: model.LocationTypeCounty, Name: "Zagrebačka županija", ParentID: &parent, Lat: &lat, Lon: &lon}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListCounties(context.Background())
	if err != nil {
		t.Fatalf("list counties: %v", err)
	}
	if len(got) != 1 || got[0].ID != "hr-01" || got[0].Type != model.LocationTypeCounty {
		t.Fatalf("got %+v", got)
	}
}

func TestListNeighbourhoods(t *testing.T) {
	parent := "osijek"
	repo := &mockRepo{locExists: true, neighbourhoods: []model.Location{{ID: "gornji-grad", Type: model.LocationTypeNeighbourhood, ParentID: &parent, Name: "Gornji grad"}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListNeighbourhoods(context.Background(), "osijek")
	if err != nil {
		t.Fatalf("list neighbourhoods: %v", err)
	}
	if len(got) != 1 || got[0].ID != "gornji-grad" {
		t.Fatalf("got %+v", got)
	}
}

func TestListNeighbourhoodsUnknownLocation(t *testing.T) {
	svc := newSvc(&mockRepo{locExists: false}, &mockPub{})
	_, err := svc.ListNeighbourhoods(context.Background(), "no-such-location")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}
