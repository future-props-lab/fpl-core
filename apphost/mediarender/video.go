package mediarender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

const VideoAlgorithm = "source-video-cover-webp-v1"

func videoPreviewFailed() error {
	return fault.New(422, "preview_failed", "内容预览生成失败，请重试或下载原文件")
}
func videoUnavailable() error {
	return fault.New(503, "media_engine_unavailable", "视频预览工具尚未配置或不可用")
}
func supportedThumbnailSource(kind, mime string) bool {
	switch kind {
	case "image":
		switch mime {
		case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/svg+xml":
			return true
		}
	case "video":
		switch mime {
		case "video/mp4", "video/quicktime", "video/webm", "video/x-matroska", "video/matroska", "application/x-matroska", "application/octet-stream":
			return true
		}
	}
	return false
}

// VideoEngine owns only disposable, bounded temporary input copies. FFmpeg is
// an explicit verified deployment path, never resolved through Host PATH. The
// Python encoder sees only a bounded PNG, not the original or a tool command.
type VideoEngine struct {
	FFmpeg  string
	Encoder PythonEngine
	runTool func(context.Context, string, []string) ([]byte, bool, error)
}

func videoDemuxer(source io.ReaderAt, size int64) (string, error) {
	head := make([]byte, min(size, 32))
	n, err := source.ReadAt(head, 0)
	if n != len(head) || (err != nil && err != io.EOF) {
		return "", videoPreviewFailed()
	}
	if len(head) >= 16 && bytes.Contains(head[4:16], []byte("ftyp")) {
		return "mov", nil
	}
	if bytes.HasPrefix(head, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		return "matroska", nil
	}
	return "", videoPreviewFailed()
}
func (e VideoEngine) Thumbnail(ctx context.Context, source io.ReaderAt, size int64, width int) (Image, error) {
	var out Image
	if !filepath.IsAbs(e.FFmpeg) {
		return out, videoUnavailable()
	}
	tool, err := os.Stat(e.FFmpeg)
	if err != nil || !tool.Mode().IsRegular() || tool.Mode().Perm()&0111 == 0 {
		return out, videoUnavailable()
	}
	if source == nil || size <= 0 || size > MaxOriginalBytes {
		return out, videoPreviewFailed()
	}
	if err := (Variant{Size: width, Page: 1}).Validate(); err != nil {
		return out, err
	}
	demuxer, err := videoDemuxer(source, size)
	if err != nil {
		return out, err
	}
	directory, err := os.MkdirTemp("", "fpl-media-video-")
	if err != nil {
		return out, videoUnavailable()
	}
	allocated := directory
	clean := true
	defer func() {
		if clean {
			os.RemoveAll(allocated)
		}
	}()
	directory, err = filepath.EvalSymlinks(directory)
	if err != nil {
		return out, videoUnavailable()
	}
	if _, err := privatefile.CheckRoot(directory); err != nil {
		return out, videoUnavailable()
	}
	file, err := os.OpenFile(filepath.Join(directory, "original"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return out, videoUnavailable()
	}
	hash := sha256.New()
	copied, copyErr := io.CopyBuffer(io.MultiWriter(file, hash), contextReader{ctx, io.NewSectionReader(source, 0, size)}, make([]byte, 64<<10))
	if copyErr == nil {
		copyErr = file.Sync()
	}
	closeErr := file.Close()
	if copyErr != nil {
		return out, copyErr
	}
	if closeErr != nil || copied != size {
		return out, videoPreviewFailed()
	}
	originalSHA := hex.EncodeToString(hash.Sum(nil))
	run := e.runTool
	if run == nil {
		run = runVideoTool
	}
	for _, position := range []string{"1", "0"} {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		// Preserve Source seek order and scale semantics (including enlargement).
		args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-ss", position, "-protocol_whitelist", "file,pipe", "-f", demuxer, "-i", file.Name(), "-frames:v", "1", "-vf", "scale=" + videoSize(width) + ":" + videoSize(width) + ":force_original_aspect_ratio=decrease", "-c:v", "png", "-f", "image2pipe", "pipe:1"}
		pixels, confirmed, err := run(ctx, e.FFmpeg, args)
		if !confirmed {
			clean = false
			return out, err
		}
		if err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			var problem *fault.Error
			if errors.As(err, &problem) && problem.Status == 503 {
				return out, err
			}
			continue
		}
		if len(pixels) == 0 {
			continue
		}
		encoded, err := e.Encoder.VideoCover(ctx, bytes.NewReader(pixels), int64(len(pixels)), width)
		if err != nil {
			var problem *fault.Error
			if errors.As(err, &problem) && problem.Code == "preview_failed" {
				continue // Source retries a confirmed failed PNG encode at position zero.
			}
			return out, err
		}
		pngSHA := sha256.Sum256(pixels)
		if encoded.SHA256 != hex.EncodeToString(pngSHA[:]) {
			return out, fault.New(503, "media_engine_invalid", "视频预览编码回执无效")
		}
		encoded.SHA256 = originalSHA
		return encoded, nil
	}
	return out, videoPreviewFailed()
}
func videoSize(value int) string {
	switch value {
	case 128:
		return "128"
	case 320:
		return "320"
	case 640:
		return "640"
	case 1280:
		return "1280"
	}
	return "invalid"
}

// runVideoTool confirms group cleanup before any fallback or workspace removal.
// Stdout is bounded and stderr never escapes; no caller-supplied PID exists.
func runVideoTool(parent context.Context, executable string, args []string) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	session, err := process.StartDuplex(ctx, process.DuplexOptions{Executable: executable, Args: args, Env: []string{"PATH=/usr/bin:/bin", "LANG=en_US.UTF-8"}})
	if err != nil {
		return nil, true, videoUnavailable()
	}
	session.Stdin().Close()
	type readResult struct {
		body []byte
		err  error
	}
	done := make(chan readResult, 1)
	go func() {
		body, err := io.ReadAll(io.LimitReader(session.Stdout(), MaxOutputBytes+1))
		done <- readResult{body, err}
	}()
	var read readResult
	select {
	case read = <-done:
	case <-ctx.Done():
		session.Close()
		read = <-done
	}
	if read.err != nil || len(read.body) > MaxOutputBytes {
		session.Close()
	}
	_, waitErr := session.Wait()
	closeErr := session.Close()
	if errors.Is(waitErr, process.ErrDuplexCleanup) || errors.Is(closeErr, process.ErrDuplexCleanup) {
		return nil, false, errors.Join(fault.New(503, "media_cleanup_unconfirmed", "视频预览工具回收尚未确认"), process.ErrDuplexCleanup)
	}
	if parent.Err() != nil {
		return nil, true, parent.Err()
	}
	if ctx.Err() != nil || waitErr != nil || read.err != nil || len(read.body) > MaxOutputBytes {
		return nil, true, videoPreviewFailed()
	}
	return read.body, true, nil
}
