package media_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/fv-fer/emptio/internal/pkg/media"
)

func TestIsVideoContentType(t *testing.T) {
	cases := map[string]bool{
		"image/jpeg":      false,
		"image/webp":      false,
		"video/mp4":       true,
		"VIDEO/QUICKTIME": true,
		"video/":          true,
	}
	for ct, want := range cases {
		if got := media.IsVideoContentType(ct); got != want {
			t.Errorf("IsVideoContentType(%q) = %v, want %v", ct, got, want)
		}
	}
}

// fakeProcessor copies the source into outDir/{name} files without ffmpeg,
// letting ProcessUpload's lifecycle be tested anywhere.
type fakeProcessor struct{}

func (fakeProcessor) Process(_ context.Context, _, outDir, _ string) (map[string]string, error) {
	return map[string]string{"thumb": outDir + "/thumb.webp", "web": outDir + "/web.webp"}, nil
}

func TestProcessUploadReturnsSizesAndCleanup(t *testing.T) {
	srcPath, sizes, cleanup, err := media.ProcessUpload(context.Background(),
		fakeProcessor{}, strings.NewReader("fake-image"), "image/jpeg")
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	defer cleanup()
	if srcPath == "" {
		t.Fatal("srcPath must not be empty")
	}
	if len(sizes) != 2 {
		t.Fatalf("sizes = %v, want 2", sizes)
	}
	if sizes["thumb"] == "" || sizes["web"] == "" {
		t.Fatalf("sizes = %v", sizes)
	}
}

// processorFunc adapts a bare func to the Processor interface.
type processorFunc func(ctx context.Context, srcPath, outDir, contentType string) (map[string]string, error)

func (f processorFunc) Process(ctx context.Context, srcPath, outDir, contentType string) (map[string]string, error) {
	return f(ctx, srcPath, outDir, contentType)
}

func TestProcessUploadCleansUpOnProcessorError(t *testing.T) {
	boom := processorFunc(func(context.Context, string, string, string) (map[string]string, error) {
		return nil, errors.New("ffmpeg died")
	})
	_, _, cleanup, err := media.ProcessUpload(context.Background(), boom, strings.NewReader("x"), "image/jpeg")
	if err == nil {
		t.Fatal("want error from processor")
	}
	// ProcessUpload already removed the temp dir on error; cleanup is nil.
	if cleanup != nil {
		t.Fatal("cleanup must be nil after an error")
	}
}
