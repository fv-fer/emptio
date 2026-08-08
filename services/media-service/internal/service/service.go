// Package service holds the media business logic: upload, transcode to
// thumb/web/hd WebP sizes, store + presign, and event publishing (failures
// logged not fatal).
package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
	"github.com/fv-fer/emptio/services/media-service/internal/processor"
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
	tmpDir, err := os.MkdirTemp("", "media-upload-*")
	if err != nil {
		return nil, nil, fmt.Errorf("temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// Materialize the upload so it can feed both storage and ffmpeg.
	srcPath := filepath.Join(tmpDir, "orig")
	written, err := s.writeTemp(srcPath, src)
	if err != nil {
		return nil, nil, err
	}
	if size <= 0 {
		size = written
	}

	id := idgen.NewID()
	origKey := "orig/" + id
	if err := s.storage.EnsureBucket(ctx, bucketMedia); err != nil {
		return nil, nil, err
	}
	// The original is only consumed by the transcoder; after processing nothing
	// reads it. Videos are NOT stored as originals — the 720p/30s mp4 is the
	// only artifact kept, saving the raw upload's space. Images keep the
	// original (cheap, and it's the source of truth for the webp variants).
	if !processor.IsVideoContentType(contentType) {
		orig, err := os.Open(srcPath)
		if err != nil {
			return nil, nil, fmt.Errorf("open original: %w", err)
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

	outDir := filepath.Join(tmpDir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("out dir: %w", err)
	}
	sizes, err := s.processor.Process(ctx, srcPath, outDir, contentType)
	if err != nil {
		_ = s.repo.SetStatus(ctx, id, model.StatusFailed)
		return nil, nil, fmt.Errorf("process media: %w", err)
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
