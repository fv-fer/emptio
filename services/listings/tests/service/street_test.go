package service_test

import (
	"context"
	"errors"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestStreetsScopesANeighbourhoodToItsCity(t *testing.T) {
	parent := "hr-21-zagreb"
	repo := &mockRepo{
		location: &model.Location{ID: "hr-21-zagreb-centar", Type: model.LocationTypeNeighbourhood, ParentID: &parent},
		streets:  []model.Street{{ID: "st-1", CityID: parent, Name: "Ilica", Lat: 45.81, Lon: 15.92}},
	}
	svc := newSvc(repo, &mockPub{})

	got, err := svc.Streets(context.Background(), "hr-21-zagreb-centar", "  ilic  ", 5)
	if err != nil {
		t.Fatalf("streets: %v", err)
	}
	if len(got) != 1 || got[0].Name != "Ilica" {
		t.Fatalf("unexpected streets: %+v", got)
	}
	// Streets are bucketed by city, so a neighbourhood pick must resolve upward.
	if repo.streetCity != parent {
		t.Fatalf("searched city %q, want %q", repo.streetCity, parent)
	}
	if repo.streetQuery != "ilic" {
		t.Fatalf("query %q, want the trimmed %q", repo.streetQuery, "ilic")
	}
	if repo.streetLimit != 5 {
		t.Fatalf("limit %d, want 5", repo.streetLimit)
	}
}

// A one-letter query matches hundreds of streets and helps nobody, so it never
// reaches the database.
func TestStreetsShortQuerySkipsTheLookup(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvc(repo, &mockPub{})

	got, err := svc.Streets(context.Background(), "hr-21-zagreb", "i", 8)
	if err != nil {
		t.Fatalf("streets: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no suggestions, got %+v", got)
	}
	if repo.streetQuery != "" {
		t.Fatal("a too-short query must not reach the repository")
	}
}

// Counties and the country have no streets bucketed to them: empty, not an error.
func TestStreetsCountyHasNoScope(t *testing.T) {
	repo := &mockRepo{location: &model.Location{ID: "hr-21", Type: model.LocationTypeCounty}}
	svc := newSvc(repo, &mockPub{})

	got, err := svc.Streets(context.Background(), "hr-21", "ilic", 8)
	if err != nil {
		t.Fatalf("streets: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("county should have no streets, got %+v", got)
	}
}

func TestStreetsUnknownLocationIsInvalidInput(t *testing.T) {
	repo := &mockRepo{noLocation: true}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.Streets(context.Background(), "no-such-place", "ilic", 8)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("want invalid input, got %v", err)
	}
}

func TestStreetsPropagatesRepositoryErrors(t *testing.T) {
	repo := &mockRepo{streetErr: errors.New("db down")}
	svc := newSvc(repo, &mockPub{})

	if _, err := svc.Streets(context.Background(), "hr-21-zagreb", "ilic", 8); err == nil {
		t.Fatal("expected the repository error to surface")
	}
}
