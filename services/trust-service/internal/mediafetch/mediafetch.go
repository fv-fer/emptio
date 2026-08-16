// Package mediafetch downloads uploaded media from object storage for
// image-aware category suggestion. Keys are derived from the media id (the
// media-service layout): processed sizes live at proc/{id}/{size}.webp,
// image originals at orig/{id}.
package mediafetch

import (
	"context"
	"fmt"
	"strings"
)

// bucket is the MinIO bucket media-service writes to.
const bucket = "media"

// Storage is the fetcher's view of object storage.
type Storage interface {
	Get(ctx context.Context, bucket, key string) ([]byte, error)
}

// MinioFetcher fetches the first available media variant for an id.
type MinioFetcher struct {
	store Storage
}

func New(store Storage) *MinioFetcher {
	return &MinioFetcher{store: store}
}

// Fetch downloads a media variant in preference order: the 800px web WebP
// (smallest analysis-friendly image), the video poster, then the full-res
// original. Returns the bytes and their content type, or an error when no
// variant exists.
func (f *MinioFetcher) Fetch(ctx context.Context, mediaID string) ([]byte, string, error) {
	var lastErr error
	for _, key := range candidateKeys(mediaID) {
		data, err := f.store.Get(ctx, bucket, key)
		if err == nil {
			return data, contentTypeFor(key), nil
		}
		lastErr = err
	}
	return nil, "", fmt.Errorf("media %s: %w", mediaID, lastErr)
}

func candidateKeys(id string) []string {
	return []string{
		"proc/" + id + "/web.webp",
		"proc/" + id + "/thumb.webp",
		"orig/" + id,
	}
}

func contentTypeFor(key string) string {
	if strings.HasSuffix(key, ".webp") {
		return "image/webp"
	}
	return "application/octet-stream"
}
