package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
	"github.com/fv-fer/emptio/services/media-service/internal/service"
)

// mockRepo implements service.Repository. GetByID COPIES structs so that
// service-side mutations never alias the mock's stored state.
type mockRepo struct {
	media        *model.Media
	created      *model.Media
	createErr    error
	getErr       error
	setStatusErr error
	createCount  int
	setCount     int
	statusSet    []string
}

func (m *mockRepo) Create(_ context.Context, med *model.Media) error {
	m.createCount++
	cp := *med
	m.created = &cp
	m.media = &cp
	return m.createErr
}

func (m *mockRepo) GetByID(_ context.Context, id string) (*model.Media, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	if m.media == nil || m.media.ID != id {
		return nil, nil
	}
	cp := *m.media
	return &cp, nil
}

func (m *mockRepo) SetStatus(_ context.Context, id, status string) error {
	m.setCount++
	m.statusSet = append(m.statusSet, status)
	if m.media != nil && m.media.ID == id {
		cp := *m.media
		cp.Status = status
		m.media = &cp
	}
	return m.setStatusErr
}

type putCall struct {
	bucket      string
	key         string
	size        int64
	contentType string
}

// mockStorage implements service.Storage.
type mockStorage struct {
	putCalls          []putCall
	presigned         map[string]string
	ensureBucketCount int
	putErr            error
	presignErr        error
	ensureErr         error
}

func (m *mockStorage) EnsureBucket(_ context.Context, bucket string) error {
	m.ensureBucketCount++
	return m.ensureErr
}

func (m *mockStorage) Put(_ context.Context, bucket, key string, _ io.Reader, size int64, contentType string) error {
	m.putCalls = append(m.putCalls, putCall{bucket: bucket, key: key, size: size, contentType: contentType})
	return m.putErr
}

func (m *mockStorage) Get(_ context.Context, _, _ string) ([]byte, error) {
	return nil, errors.New("not implemented in mock")
}

func (m *mockStorage) PresignedURL(_ context.Context, bucket, key string, _ time.Duration) (string, error) {
	if m.presignErr != nil {
		return "", m.presignErr
	}
	if u, ok := m.presigned[key]; ok {
		return u, nil
	}
	return "http://s3.example/" + key, nil
}

// mockProcessor returns pre-created output files so the service can open them.
type mockProcessor struct {
	sizes map[string]string
	err   error
}

func (m *mockProcessor) Process(_ context.Context, _ string, _ string, _ string) (map[string]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.sizes, nil
}

type mockPub struct {
	err    error
	events []model.MediaProcessedEvent
}

func (m *mockPub) PublishProcessed(_ context.Context, evt model.MediaProcessedEvent) error {
	m.events = append(m.events, evt)
	return m.err
}

// newSizes creates real output files for the mock processor and returns the
// size→path map plus the temp dir.
func newSizes(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	sizes := make(map[string]string, 3)
	for _, name := range []string{"thumb", "web", "hd"} {
		p := filepath.Join(dir, name+".webp")
		if err := os.WriteFile(p, []byte("webp-bytes"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		sizes[name] = p
	}
	return sizes
}

// newVideoSizes creates real output files for the mock processor (poster webp
// + transcoded mp4) and returns the name→path map plus the temp dir.
func newVideoSizes(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	sizes := make(map[string]string, 2)
	poster := filepath.Join(dir, "thumb.webp")
	if err := os.WriteFile(poster, []byte("webp-bytes"), 0o644); err != nil {
		t.Fatalf("write poster: %v", err)
	}
	sizes["thumb"] = poster
	mp4 := filepath.Join(dir, "video.mp4")
	if err := os.WriteFile(mp4, []byte("mp4-bytes"), 0o644); err != nil {
		t.Fatalf("write mp4: %v", err)
	}
	sizes["video"] = mp4
	return sizes
}

func newSvc(repo *mockRepo, st *mockStorage, proc *mockProcessor, pub *mockPub) *service.Service {
	return service.New(repo, st, proc, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestProcessUploadSuccess(t *testing.T) {
	repo := &mockRepo{}
	st := &mockStorage{presigned: map[string]string{
		"proc/x/thumb.webp": "http://s3/thumb-url",
	}}
	proc := &mockProcessor{sizes: newSizes(t)}
	pub := &mockPub{}
	svc := newSvc(repo, st, proc, pub)

	src := strings.NewReader("fake-image-bytes")
	media, urls, err := svc.ProcessUpload(context.Background(), "lst-1", src, 17, "image/jpeg")
	if err != nil {
		t.Fatalf("process upload: %v", err)
	}

	if media.ID == "" {
		t.Fatal("expected generated ID")
	}
	if media.ListingID != "lst-1" {
		t.Fatalf("listing_id = %q, want lst-1", media.ListingID)
	}
	if media.OrigKey != "orig/"+media.ID {
		t.Fatalf("orig_key = %q, want orig/%s", media.OrigKey, media.ID)
	}
	if media.Status != model.StatusProcessed {
		t.Fatalf("status = %q, want processed", media.Status)
	}
	if media.CreatedAt.IsZero() {
		t.Fatal("created_at not set")
	}
	if len(urls) != 3 {
		t.Fatalf("urls = %v, want 3 sizes", urls)
	}
	for _, name := range []string{"thumb", "web", "hd"} {
		if urls[name] == "" {
			t.Fatalf("urls[%s] empty", name)
		}
	}

	// Storage: bucket ensured once, original put, one put per size.
	if st.ensureBucketCount != 1 {
		t.Fatalf("EnsureBucket called %d times, want 1", st.ensureBucketCount)
	}
	if len(st.putCalls) != 4 {
		t.Fatalf("Put called %d times, want 4 (orig + 3 sizes): %+v", len(st.putCalls), st.putCalls)
	}
	orig := st.putCalls[0]
	if orig.bucket != "media" || orig.key != "orig/"+media.ID {
		t.Fatalf("orig put = %+v", orig)
	}
	if orig.size != 17 || orig.contentType != "image/jpeg" {
		t.Fatalf("orig put size/content = %d/%q, want 17/image/jpeg", orig.size, orig.contentType)
	}
	procKeys := map[string]bool{}
	for _, c := range st.putCalls[1:] {
		if c.bucket != "media" || c.contentType != "image/webp" {
			t.Fatalf("proc put = %+v, want bucket media + image/webp", c)
		}
		procKeys[c.key] = true
	}
	for _, name := range []string{"thumb", "web", "hd"} {
		key := "proc/" + media.ID + "/" + name + ".webp"
		if !procKeys[key] {
			t.Fatalf("missing proc put for %s (key %s); got %v", name, key, procKeys)
		}
	}

	// Status transitions: created processing, then processed.
	if repo.created == nil || repo.created.Status != model.StatusProcessing {
		t.Fatalf("created status = %+v, want processing", repo.created)
	}
	if len(repo.statusSet) != 1 || repo.statusSet[0] != model.StatusProcessed {
		t.Fatalf("statusSet = %v, want [processed]", repo.statusSet)
	}

	// Publish.
	if len(pub.events) != 1 {
		t.Fatalf("expected 1 published event, got %d", len(pub.events))
	}
	evt := pub.events[0]
	if evt.ID != media.ID || evt.ListingID != "lst-1" {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if len(evt.URLs) != 3 {
		t.Fatalf("event urls = %v", evt.URLs)
	}
	if evt.ProcessedAt.IsZero() {
		t.Fatal("event processed_at not set")
	}
}

func TestProcessUploadVideo(t *testing.T) {
	repo := &mockRepo{}
	st := &mockStorage{presigned: map[string]string{
		"proc/x/thumb.webp": "http://s3/thumb-url",
		"proc/x/video.mp4":  "http://s3/video-url",
	}}
	proc := &mockProcessor{sizes: newVideoSizes(t)}
	pub := &mockPub{}
	svc := newSvc(repo, st, proc, pub)

	src := strings.NewReader("fake-video-bytes")
	media, urls, err := svc.ProcessUpload(context.Background(), "lst-1", src, 22, "video/mp4")
	if err != nil {
		t.Fatalf("process upload: %v", err)
	}
	if media.Status != model.StatusProcessed {
		t.Fatalf("status = %q, want processed", media.Status)
	}
	if media.OrigKey != "" {
		t.Fatalf("orig_key = %q, want empty for video (original not stored)", media.OrigKey)
	}
	if len(urls) != 2 {
		t.Fatalf("urls = %v, want 2 (thumb + video)", urls)
	}
	if urls["thumb"] == "" || urls["video"] == "" {
		t.Fatalf("urls missing thumb/video: %v", urls)
	}
	// Poster webp + mp4 only — the video original is never stored.
	if len(st.putCalls) != 2 {
		t.Fatalf("Put called %d times, want 2 (thumb.webp + video.mp4): %+v", len(st.putCalls), st.putCalls)
	}
	byKey := map[string]putCall{}
	for _, c := range st.putCalls {
		byKey[c.key] = c
	}
	if c, ok := byKey["proc/"+media.ID+"/thumb.webp"]; !ok || c.contentType != "image/webp" {
		t.Fatalf("poster put = %+v (map %v)", c, byKey)
	}
	if c, ok := byKey["proc/"+media.ID+"/video.mp4"]; !ok || c.contentType != "video/mp4" {
		t.Fatalf("video put = %+v (map %v)", c, byKey)
	}
	if len(pub.events) != 1 {
		t.Fatalf("expected 1 published event, got %d", len(pub.events))
	}
}

func TestProcessUploadProcessorError(t *testing.T) {
	repo := &mockRepo{}
	st := &mockStorage{}
	proc := &mockProcessor{err: errors.New("ffmpeg exploded")}
	pub := &mockPub{}
	svc := newSvc(repo, st, proc, pub)

	_, _, err := svc.ProcessUpload(context.Background(), "lst-1", strings.NewReader("data"), 4, "image/jpeg")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	// Processing runs before anything is persisted: on failure there is no
	// media row, no stored objects, and no event (sharedmedia.ProcessUpload
	// owns the transcode step and cleans up its temp dir).
	if len(repo.statusSet) != 0 {
		t.Fatalf("statusSet = %v, want [] (no row created)", repo.statusSet)
	}
	if len(st.putCalls) != 0 {
		t.Fatalf("Put calls = %d, want 0 (nothing stored)", len(st.putCalls))
	}
	if len(pub.events) != 0 {
		t.Fatal("published despite processing failure")
	}
}

func TestProcessUploadPublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{}
	st := &mockStorage{}
	proc := &mockProcessor{sizes: newSizes(t)}
	pub := &mockPub{err: errors.New("kafka down")}
	svc := newSvc(repo, st, proc, pub)

	media, urls, err := svc.ProcessUpload(context.Background(), "lst-1", strings.NewReader("data"), 4, "image/jpeg")
	if err != nil {
		t.Fatalf("upload must succeed despite publish failure, got %v", err)
	}
	if media.Status != model.StatusProcessed {
		t.Fatalf("status = %q, want processed", media.Status)
	}
	if len(urls) != 3 {
		t.Fatalf("urls = %v", urls)
	}
	if len(repo.statusSet) != 1 || repo.statusSet[0] != model.StatusProcessed {
		t.Fatalf("statusSet = %v, want [processed]", repo.statusSet)
	}
}

func TestProcessUploadStoragePutError(t *testing.T) {
	repo := &mockRepo{}
	st := &mockStorage{putErr: errors.New("minio down")}
	proc := &mockProcessor{sizes: newSizes(t)}
	pub := &mockPub{}
	svc := newSvc(repo, st, proc, pub)

	_, _, err := svc.ProcessUpload(context.Background(), "lst-1", strings.NewReader("data"), 4, "image/jpeg")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if repo.createCount != 0 {
		t.Fatalf("repo.Create called before storage succeeded: %d", repo.createCount)
	}
	if len(pub.events) != 0 {
		t.Fatal("published on failed upload")
	}
}

func TestProcessUploadStoragePresignErrorMarksFailed(t *testing.T) {
	repo := &mockRepo{}
	st := &mockStorage{presignErr: errors.New("presign down")}
	proc := &mockProcessor{sizes: newSizes(t)}
	pub := &mockPub{}
	svc := newSvc(repo, st, proc, pub)

	_, _, err := svc.ProcessUpload(context.Background(), "lst-1", strings.NewReader("data"), 4, "image/jpeg")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if len(repo.statusSet) != 1 || repo.statusSet[0] != model.StatusFailed {
		t.Fatalf("statusSet = %v, want [failed]", repo.statusSet)
	}
}

func TestGetSuccess(t *testing.T) {
	repo := &mockRepo{media: &model.Media{ID: "med-1", ListingID: "lst-1", Status: model.StatusProcessed}}
	svc := newSvc(repo, &mockStorage{}, &mockProcessor{}, &mockPub{})
	got, err := svc.Get(context.Background(), "med-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ID != "med-1" || got.ListingID != "lst-1" {
		t.Fatalf("got %+v", got)
	}
}

func TestGetNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockStorage{}, &mockProcessor{}, &mockPub{})
	_, err := svc.Get(context.Background(), "nope")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}
