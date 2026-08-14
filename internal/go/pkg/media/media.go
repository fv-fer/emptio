// Package media provides the shared FFmpeg transcode pipeline: source media
// becomes thumb/web/hd WebP sizes (images) or poster + H.264 MP4 (videos).
package media

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// Processor converts the source file at srcPath into output files under
// outDir, returning a size→output-file-path map (e.g. {"thumb": .../thumb.webp}).
// contentType is the upload's Content-Type and selects the pipeline: image/*
// → WebP sizes, video/* → poster + MP4.
type Processor interface {
	Process(ctx context.Context, srcPath, outDir, contentType string) (map[string]string, error)
}

// SizeSpec names one output size and its target width in pixels.
type SizeSpec struct {
	Name  string
	Width int
}

// Sizes are the image outputs produced for every image upload: a small thumb,
// a mid-size web view, and an HD variant.
var Sizes = []SizeSpec{
	{Name: "thumb", Width: 200},
	{Name: "web", Width: 800},
	{Name: "hd", Width: 1600},
}

// Video outputs: a poster frame (thumb) and the transcoded H.264 MP4.
const (
	videoPosterName = "thumb"
	videoFileName   = "video"
	// VideoTargetSeconds caps transcoded video length (max 30s).
	VideoTargetSeconds = 30
	// VideoTargetHeight is the 720p output height; width is derived to keep
	// the aspect ratio.
	VideoTargetHeight = 720
	// VideoTargetFPS forces a constant 30 fps output.
	VideoTargetFPS = 30
)

// FFmpegProcessor shells out to ffmpeg (present in the container image).
// Images are transcoded to WebP at the configured sizes; videos are trimmed to
// 30s, scaled to 720p at 30 fps, and encoded as H.264 MP4 (with AAC audio).
type FFmpegProcessor struct{}

func NewFFmpegProcessor() *FFmpegProcessor { return &FFmpegProcessor{} }

func (p *FFmpegProcessor) Process(ctx context.Context, srcPath, outDir, contentType string) (map[string]string, error) {
	if IsVideoContentType(contentType) {
		return p.processVideo(ctx, srcPath, outDir)
	}
	return p.processImage(ctx, srcPath, outDir)
}

// IsVideoContentType reports whether the upload Content-Type selects the
// video pipeline.
func IsVideoContentType(ct string) bool {
	return strings.HasPrefix(strings.ToLower(ct), "video/")
}

func (p *FFmpegProcessor) processImage(ctx context.Context, srcPath, outDir string) (map[string]string, error) {
	out := make(map[string]string, len(Sizes))
	for _, spec := range Sizes {
		dst := filepath.Join(outDir, spec.Name+".webp")
		if err := p.convertWebP(ctx, srcPath, dst, spec.Width); err != nil {
			return nil, fmt.Errorf("transcode %s: %w", spec.Name, err)
		}
		out[spec.Name] = dst
	}
	return out, nil
}

// processVideo extracts a poster frame and transcodes the clip to
// 720p/30fps/H.264 MP4 capped at VideoTargetSeconds. Audio is kept (AAC).
func (p *FFmpegProcessor) processVideo(ctx context.Context, srcPath, outDir string) (map[string]string, error) {
	poster := filepath.Join(outDir, videoPosterName+".webp")
	if err := p.convertPoster(ctx, srcPath, poster); err != nil {
		return nil, fmt.Errorf("poster: %w", err)
	}
	mp4 := filepath.Join(outDir, videoFileName+".mp4")
	if err := p.convertMP4(ctx, srcPath, mp4); err != nil {
		return nil, fmt.Errorf("video: %w", err)
	}
	return map[string]string{videoPosterName: poster, videoFileName: mp4}, nil
}

// convertPoster extracts a single frame (first) as a WebP thumbnail.
func (p *FFmpegProcessor) convertPoster(ctx context.Context, srcPath, dst string) error {
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-y", "-i", srcPath,
		"-map_metadata", "-1",
		"-frames:v", "1",
		"-vf", fmt.Sprintf("scale=%d:-2", Sizes[0].Width),
		"-c:v", "libwebp", "-q:v", "80",
		dst)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, stderr.String())
	}
	return nil
}

func (p *FFmpegProcessor) convertWebP(ctx context.Context, srcPath, dst string, width int) error {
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

// convertMP4 transcodes to H.264 MP4: max VideoTargetSeconds, 720p height
// (aspect preserved), constant 30 fps, yuv420p for browser playback, AAC
// audio, faststart for streaming.
func (p *FFmpegProcessor) convertMP4(ctx context.Context, srcPath, dst string) error {
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-y", "-i", srcPath,
		"-map_metadata", "-1",
		"-t", fmt.Sprintf("%d", VideoTargetSeconds),
		"-vf", fmt.Sprintf("scale=-2:%d,fps=%d", VideoTargetHeight, VideoTargetFPS),
		"-c:v", "libx264", "-profile:v", "main", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "128k",
		"-movflags", "+faststart",
		dst)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, stderr.String())
	}
	return nil
}
