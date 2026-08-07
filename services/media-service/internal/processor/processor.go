// Package processor converts source media into the thumb/web/hd WebP sizes.
package processor

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
)

// Processor converts the source file at srcPath into output files under
// outDir, returning a size→output-file-path map (e.g. {"thumb": .../thumb.webp}).
type Processor interface {
	Process(ctx context.Context, srcPath, outDir string) (map[string]string, error)
}

// SizeSpec names one output size and its target width in pixels.
type SizeSpec struct {
	Name  string
	Width int
}

// Sizes are the outputs produced for every upload: a small thumb, a
// mid-size web view, and an HD variant.
var Sizes = []SizeSpec{
	{Name: "thumb", Width: 200},
	{Name: "web", Width: 800},
	{Name: "hd", Width: 1600},
}

// FFmpegProcessor shells out to ffmpeg (present in the container image) to
// transcode each size to WebP, preserving aspect ratio.
type FFmpegProcessor struct{}

func NewFFmpegProcessor() *FFmpegProcessor { return &FFmpegProcessor{} }

func (p *FFmpegProcessor) Process(ctx context.Context, srcPath, outDir string) (map[string]string, error) {
	out := make(map[string]string, len(Sizes))
	for _, spec := range Sizes {
		dst := filepath.Join(outDir, spec.Name+".webp")
		if err := p.convert(ctx, srcPath, dst, spec.Width); err != nil {
			return nil, fmt.Errorf("transcode %s: %w", spec.Name, err)
		}
		out[spec.Name] = dst
	}
	return out, nil
}

func (p *FFmpegProcessor) convert(ctx context.Context, srcPath, dst string, width int) error {
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-y", "-i", srcPath,
		"-map_metadata", "-1",
		"-vf", fmt.Sprintf("scale=%d:-2", width),
		"-c:v", "libwebp", "-q:v", "80",
		dst)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, stderr.String())
	}
	return nil
}
