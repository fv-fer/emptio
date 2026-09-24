package model

import "time"

// ListingReport is the trust service's view of a listings.reported event.
// ReportCount is the total count computed by listings at publish time; the
// consumer compares it against the threshold locally.
type ListingReport struct {
	ListingID   string
	ReporterID  string
	Reason      string
	ReportCount int
	CreatedAt   time.Time
}
