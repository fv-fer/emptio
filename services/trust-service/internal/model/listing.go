// Package model defines the trust domain types.
package model

import "time"

// Listing is the trust service's view of a listing, decoded from
// listings.created events. ImageData/ImageContentType are populated only on
// the live suggest path when a media_id was provided (image-aware scoring).
type Listing struct {
	ID               string
	SellerID         string
	Title            string
	Description      string
	PriceCents       int64
	CategoryID       string
	LocationID       string
	Status           string
	ImageURLs        []string
	ImageData        []byte
	ImageContentType string
	CreatedAt        time.Time
}
