package model_test

import (
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/media-service/internal/model"
)

func TestStatusConstants(t *testing.T) {
	if model.StatusProcessing != "processing" {
		t.Fatalf("StatusProcessing = %q, want processing", model.StatusProcessing)
	}
	if model.StatusProcessed != "processed" {
		t.Fatalf("StatusProcessed = %q, want processed", model.StatusProcessed)
	}
	if model.StatusFailed != "failed" {
		t.Fatalf("StatusFailed = %q, want failed", model.StatusFailed)
	}
}

func TestMediaFields(t *testing.T) {
	now := time.Now().UTC()
	m := model.Media{
		ID:        "med-1",
		ListingID: "lst-1",
		OrigKey:   "orig/med-1",
		Status:    model.StatusProcessing,
		CreatedAt: now,
	}
	if m.ID != "med-1" || m.ListingID != "lst-1" || m.OrigKey != "orig/med-1" {
		t.Fatalf("unexpected media: %+v", m)
	}
	if m.Status != model.StatusProcessing {
		t.Fatalf("Status = %q, want processing", m.Status)
	}
	if !m.CreatedAt.Equal(now) {
		t.Fatalf("CreatedAt = %v, want %v", m.CreatedAt, now)
	}
}

func TestMediaProcessedEventFields(t *testing.T) {
	now := time.Now().UTC()
	evt := model.MediaProcessedEvent{
		ID:          "med-1",
		ListingID:   "lst-1",
		URLs:        map[string]string{"thumb": "http://s3/thumb.webp", "web": "http://s3/web.webp"},
		ProcessedAt: now,
	}
	if evt.ID != "med-1" || evt.ListingID != "lst-1" {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if len(evt.URLs) != 2 || evt.URLs["thumb"] == "" || evt.URLs["web"] == "" {
		t.Fatalf("unexpected URLs: %v", evt.URLs)
	}
	if !evt.ProcessedAt.Equal(now) {
		t.Fatalf("ProcessedAt = %v, want %v", evt.ProcessedAt, now)
	}
}
