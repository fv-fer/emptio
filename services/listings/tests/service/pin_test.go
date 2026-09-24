package service_test

import (
	"context"
	"errors"
	"math"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestPinValidation(t *testing.T) {
	cases := []struct {
		name    string
		pin     *model.Pin
		wantErr bool
	}{
		{"no pin", nil, false},
		{"seller pin next to the location", pinNearOsijek(0.002, 0.002, model.PinSourceSeller), false},
		{"street pin on the location itself", pinNearOsijek(0, 0, model.PinSourceStreet), false},
		{"NaN latitude", &model.Pin{Lat: math.NaN(), Lon: 18.6955, Source: model.PinSourceSeller}, true},
		{"infinite longitude", &model.Pin{Lat: 45.5549, Lon: math.Inf(1), Source: model.PinSourceSeller}, true},
		{"unset pin sent as 0,0", &model.Pin{Lat: 0, Lon: 0, Source: model.PinSourceSeller}, true},
		{"outside the sanity box", &model.Pin{Lat: 48.2082, Lon: 16.3738, Source: model.PinSourceSeller}, true},
		{"lat/lon swapped", &model.Pin{Lat: 18.6955, Lon: 45.5549, Source: model.PinSourceSeller}, true},
		{"empty source", pinNearOsijek(0.001, 0.001, ""), true},
		{"invented source", pinNearOsijek(0.001, 0.001, "guess"), true},
		{"a Zagreb pin on an Osijek listing (>50 km)", &model.Pin{Lat: 45.8131, Lon: 15.9775, Source: model.PinSourceSeller}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{locExists: true}
			svc := newSvc(repo, &mockPub{})
			_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100,
				"vehicles", "osijek", "", tc.pin, nil, nil, nil)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
				t.Fatalf("want invalid input, got %v", err)
			}
		})
	}
}
