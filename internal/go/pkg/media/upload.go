package media

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// ProcessUpload materializes src to a temp dir, transcodes it to the
// configured sizes, and returns the source path, the size→path map, and a
// cleanup func that removes the temp dir. srcPath is the materialized upload
// (callers that keep the original — e.g. images — copy it into storage before
// cleanup). Callers must copy outputs into storage before cleanup.
// Content-Type selects the image or video pipeline.
func ProcessUpload(ctx context.Context, proc Processor, src io.Reader, contentType string) (srcPath string, sizes map[string]string, cleanup func(), err error) {
	tmpDir, err := os.MkdirTemp("", "media-upload-*")
	if err != nil {
		return "", nil, nil, fmt.Errorf("temp dir: %w", err)
	}
	cleanup = func() { _ = os.RemoveAll(tmpDir) }

	srcPath = filepath.Join(tmpDir, "orig")
	f, err := os.Create(srcPath)
	if err != nil {
		cleanup()
		return "", nil, nil, fmt.Errorf("create temp: %w", err)
	}
	if _, err := io.Copy(f, src); err != nil {
		f.Close()
		cleanup()
		return "", nil, nil, fmt.Errorf("copy upload: %w", err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, nil, err
	}

	outDir := filepath.Join(tmpDir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		cleanup()
		return "", nil, nil, fmt.Errorf("out dir: %w", err)
	}
	sizes, err = proc.Process(ctx, srcPath, outDir, contentType)
	if err != nil {
		cleanup()
		return "", nil, nil, err
	}
	return srcPath, sizes, cleanup, nil
}
