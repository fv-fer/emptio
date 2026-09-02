// Package service holds the media business logic: upload, transcode to
// thumb/web/hd WebP sizes, store + presign, and event publishing (failures
// logged not fatal).
package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	sharedmedia "github.com/fv-fer/emptio/internal/pkg/media"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
)

const (
	bucketMedia = "media"
	presignTTL  = 24 * time.Hour
)

type Repository interface {
	Create(ctx context.Context, m *model.Media) error
	GetByID(ctx context.Context, id string) (*model.Media, error)
	SetStatus(ctx context.Context, id, status string) error
}

type Storage interface {
	EnsureBucket(ctx context.Context, bucket string) error
	Put(ctx context.Context, bucket, key string, r io.Reader, size int64, contentType string) error
	Get(ctx context.Context, bucket, key string) ([]byte, error)
	PresignedURL(ctx context.Context, bucket, key string, ttl time.Duration) (string, error)
}

type Processor interface {
	Process(ctx context.Context, srcPath, outDir, contentType string) (map[string]string, error)
}

type Publisher interface {
	PublishProcessed(ctx context.Context, evt model.MediaProcessedEvent) error
}

type Service struct {
	repo      Repository
	storage   Storage
	processor Processor
	pub       Publisher
	logger    *slog.Logger
}

func New(repo Repository, storage Storage, processor Processor, pub Publisher, logger *slog.Logger) *Service {
	return &Service{repo: repo, storage: storage, processor: processor, pub: pub, logger: logger}
}

// ProcessUpload stores the original, transcodes it to thumb/web/hd WebP
// variants, presigns each variant (24h), and publishes a media.processed
// event. On processing failure the media row is marked failed.
func (s *Service) ProcessUpload(ctx context.Context, listingID string, src io.Reader, size int64, contentType string) (*model.Media, map[string]string, error) {
	srcPath, sizes, cleanup, err := sharedmedia.ProcessUpload(ctx, s.processor, src, contentType)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()

	id := idgen.NewID()
	origKey := "orig/" + id
	if err := s.storage.EnsureBucket(ctx, bucketMedia); err != nil {
		return nil, nil, err
	}
	// The original is only consumed by the transcoder; after processing nothing
	// reads it. Videos are NOT stored as originals — the 720p/30s mp4 is the
	// only artifact kept, saving the raw upload's space. Images keep the
	// original (cheap, and it's the source of truth for the webp variants).
	if !sharedmedia.IsVideoContentType(contentType) {
		orig, err := os.Open(srcPath)
		if err != nil {
			return nil, nil, fmt.Errorf("open original: %w", err)
		}
		st, err := orig.Stat()
		if err != nil {
			orig.Close()
			return nil, nil, fmt.Errorf("stat original: %w", err)
		}
		if size <= 0 {
			size = st.Size()
		}
		putErr := s.storage.Put(ctx, bucketMedia, origKey, orig, size, contentType)
		orig.Close()
		if putErr != nil {
			return nil, nil, putErr
		}
	} else {
		origKey = ""
	}

	media := &model.Media{
		ID:        id,
		ListingID: listingID,
		OrigKey:   origKey,
		Status:    model.StatusProcessing,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.repo.Create(ctx, media); err != nil {
		return nil, nil, err
	}

	urls := make(map[string]string, len(sizes))
	for name, path := range sizes {
		ext := filepath.Ext(path)
		key := "proc/" + id + "/" + name + ext
		f, err := os.Open(path)
		if err != nil {
			_ = s.repo.SetStatus(ctx, id, model.StatusFailed)
			return nil, nil, fmt.Errorf("open %s: %w", name, err)
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			_ = s.repo.SetStatus(ctx, id, model.StatusFailed)
			return nil, nil, fmt.Errorf("stat %s: %w", name, err)
		}
		putErr := s.storage.Put(ctx, bucketMedia, key, f, st.Size(), contentTypeFor(ext))
		f.Close()
		if putErr != nil {
			_ = s.repo.SetStatus(ctx, id, model.StatusFailed)
			return nil, nil, fmt.Errorf("put %s: %w", name, putErr)
		}
		u, err := s.storage.PresignedURL(ctx, bucketMedia, key, presignTTL)
		if err != nil {
			_ = s.repo.SetStatus(ctx, id, model.StatusFailed)
			return nil, nil, fmt.Errorf("presign %s: %w", name, err)
		}
		urls[name] = u
	}

	if err := s.repo.SetStatus(ctx, id, model.StatusProcessed); err != nil {
		return nil, nil, err
	}
	media.Status = model.StatusProcessed

	if err := s.pub.PublishProcessed(ctx, model.MediaProcessedEvent{
		ID:          id,
		ListingID:   listingID,
		URLs:        urls,
		ProcessedAt: time.Now().UTC(),
	}); err != nil {
		s.logger.Error("publish media.processed", "error", err, "id", id)
	}
	return media, urls, nil
}

func (s *Service) Get(ctx context.Context, id string) (*model.Media, error) {
	m, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, sharederrors.ErrNotFound
	}
	return m, nil
}

// Content serves the stored bytes for a media asset: the processed WebP
// variants (thumb/web/hd), the 720p mp4 ("video"), or the untouched upload
// ("original", images only). Empty size defaults to "web" — listing photos
// are public marketplace content, so no auth check happens here.
func (s *Service) Content(ctx context.Context, id, size string) ([]byte, string, error) {
	m, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if m == nil {
		return nil, "", sharederrors.ErrNotFound
	}

	switch size {
	case "", "thumb", "web", "hd":
		if size == "" {
			size = "web"
		}
		data, err := s.storage.Get(ctx, bucketMedia, "proc/"+id+"/"+size+".webp")
		if err != nil {
			return nil, "", sharederrors.ErrNotFound
		}
		return data, "image/webp", nil
	case "video":
		data, err := s.storage.Get(ctx, bucketMedia, "proc/"+id+"/video.mp4")
		if err != nil {
			return nil, "", sharederrors.ErrNotFound
		}
		return data, "video/mp4", nil
	case "original":
		if m.OrigKey == "" {
			return nil, "", sharederrors.ErrNotFound
		}
		data, err := s.storage.Get(ctx, bucketMedia, m.OrigKey)
		if err != nil {
			return nil, "", sharederrors.ErrNotFound
		}
		return data, http.DetectContentType(data), nil
	default:
		return nil, "", sharederrors.ErrInvalidInput("size must be thumb, web, hd, video or original")
	}
}

func (s *Service) writeTemp(path string, src io.Reader) (int64, error) {
	f, err := os.Create(path)
	if err != nil {
		return 0, fmt.Errorf("create temp file: %w", err)
	}
	n, err := io.Copy(f, src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, fmt.Errorf("copy upload: %w", err)
	}
	return n, nil
}

// contentTypeFor maps a processed file extension to its MIME type for the
// storage Put. Everything the processor emits is webp (images/poster) or mp4
// (video); anything else falls back to application/octet-stream.
func contentTypeFor(ext string) string {
	switch ext {
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	default:
		return "application/octet-stream"
	}
}
