package model

import "time"

const (
	StatusProcessing = "processing"
	StatusProcessed  = "processed"
	StatusFailed     = "failed"
)

type Media struct {
	ID        string    `json:"id"`
	ListingID string    `json:"listing_id"`
	OrigKey   string    `json:"orig_key"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type MediaProcessedEvent struct {
	ID          string            `json:"id"`
	ListingID   string            `json:"listing_id"`
	URLs        map[string]string `json:"urls"`
	ProcessedAt time.Time         `json:"processed_at"`
}
