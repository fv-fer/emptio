package model

import "time"

// ValidReportReasons is the allowlist for the report reason field.
var ValidReportReasons = map[string]bool{
	ReportReasonFraud:       true,
	ReportReasonCounterfeit: true,
	ReportReasonProhibited:  true,
	ReportReasonOther:       true,
}

// Report is one user's report on a listing (UNIQUE per listing+reporter).
//
// Note is the reporter's own words and is optional: somebody who has just decided
// an ad is a scam should not be stopped by a required text box.
type Report struct {
	ID          string    `json:"id"`
	ListingID   string    `json:"listing_id"`
	ReporterID  string    `json:"reporter_id"`
	Reason      string    `json:"reason"`
	Note        string    `json:"note"`
	ReportCount int       `json:"report_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// ListingReportEvent is the listings.reported Avro payload. ReportCount is
// the TOTAL count for the listing after this report (computed at publish
// time in listings — trust-service just compares it to its threshold).
type ListingReportEvent struct {
	ListingID   string
	ReporterID  string
	Reason      string
	Note        string
	ReportCount int
	CreatedAt   time.Time
}

// Report reasons accepted by POST /api/v1/listings/{id}/reports.
const (
	ReportReasonFraud       = "fraud"
	ReportReasonCounterfeit = "counterfeit"
	ReportReasonProhibited  = "prohibited"
	ReportReasonOther       = "other"
)

// ReportNoteMaxLen caps Report.Note in RUNES: Croatian diacritics are two bytes
// each, so a byte limit would cut a word in half.
const ReportNoteMaxLen = 500
