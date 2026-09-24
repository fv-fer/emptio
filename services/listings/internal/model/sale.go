package model

import "time"

// SaleConfirmedEvent is the sales.confirmed Kafka payload (listings →
// auth-service): one buyer confirmed one transaction. Consumers must treat it as
// idempotent — a seller's verified sales are the DISTINCT buyers they confirmed.
type SaleConfirmedEvent struct {
	ListingID   string
	SellerID    string
	BuyerID     string
	ConfirmedAt time.Time
}

// ConfirmedSale is one confirmed sale as its seller sees it: the ad, the buyer
// and when it was confirmed — no buyer name or e-mail, because a sales list has
// no business carrying profile data (the chat already knows who they are).
type ConfirmedSale struct {
	ListingID   string    `json:"listing_id"`
	Title       string    `json:"title"`
	BuyerID     string    `json:"buyer_id"`
	ConfirmedAt time.Time `json:"confirmed_at"`
}
