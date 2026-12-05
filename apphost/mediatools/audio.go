// Package mediatools supplies bounded native media operations for application-owned inputs.
package mediatools

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

type Tools struct{ FFmpeg, FFprobe string }

func tool(environment, name string) string {
	path := os.Getenv(environment)
	if path == "" {
		path, _ = exec.LookPath(name)
	}
	if !filepath.IsAbs(path) {
		return ""
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return ""
	}
	return canonical
}

// Discover supports explicit bundled executables; the development fallback uses installed tools.
func Discover() Tools {
	return Tools{FFmpeg: tool("FPL_FFMPEG", "ffmpeg"), FFprobe: tool("FPL_FFPROBE", "ffprobe")}
}
func (t Tools) Duration(ctx context.Context, source *os.File) (int64, error) {
	if t.FFprobe == "" {
		return 0, fault.New(503, "media_tool_unavailable", "音频检查工具尚未安装")
	}
	result, err := runNative(ctx, process.Options{Executable: t.FFprobe, Args: []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-show_entries", "format=duration:stream=codec_type", "-of", "json", "/dev/fd/3"}, Files: []*os.File{source}, MaxStdout: 64 << 10, Timeout: 30 * time.Second})
	if err != nil {
		return 0, fault.New(422, "audio_metadata_invalid", "无法读取音频时长")
	}
	var value struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Type string `json:"codec_type"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(result.Output, &value); err != nil {
		return 0, fault.New(422, "audio_metadata_invalid", "无法读取音频时长")
	}
	audio := false
	for _, stream := range value.Streams {
		if stream.Type == "audio" {
			audio = true
		}
	}
	seconds, err := strconv.ParseFloat(value.Format.Duration, 64)
	if err != nil || !audio || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 || seconds > 3601 {
		return 0, fault.New(422, "audio_metadata_invalid", "音频时长无效")
	}
	length := int64(math.RoundToEven(seconds * 1000))
	if length <= 0 {
		return 0, fault.New(422, "audio_metadata_invalid", "音频时长无效")
	}
	if length > 3600000 {
		return 0, fault.New(413, "audio_too_long", "音频不能超过 60 分钟")
	}
	return length, nil
}
func milliseconds(value int64) string { return fmt.Sprintf("%d.%03d", value/1000, value%1000) }

// Clip returns a managed temporary file. The caller closes it and calls cleanup after streaming.
func (t Tools) Clip(ctx context.Context, source *os.File, staging string, start, end int64) (*os.File, func(), error) {
	if t.FFmpeg == "" {
		return nil, nil, fault.New(503, "media_tool_unavailable", "音频裁切工具尚未安装")
	}
	if start < 0 || end <= start || end > 3600000 {
		return nil, nil, fault.New(422, "clip_failed", "音频裁切范围无效")
	}
	if _, err := privatefile.CheckRoot(staging); err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp(staging, "annotation-clip-*")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	target := filepath.Join(dir, "clip.wav")
	_, err = runNative(ctx, process.Options{Executable: t.FFmpeg, Args: []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-protocol_whitelist", "file,pipe", "-i", "/dev/fd/3", "-vn", "-af", "atrim=start=" + milliseconds(start) + ":end=" + milliseconds(end) + ",asetpts=PTS-STARTPTS", "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", target}, Files: []*os.File{source}, Timeout: 120 * time.Second})
	if err != nil {
		cleanup()
		return nil, nil, fault.New(422, "clip_failed", "片段裁切失败，请检查媒体运行环境")
	}
	if err := os.Chmod(target, 0600); err != nil {
		cleanup()
		return nil, nil, err
	}
	f, err := os.Open(target)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128<<20 {
		f.Close()
		cleanup()
		return nil, nil, fault.New(422, "clip_failed", "音频裁切结果无效或超过大小限制")
	}
	return f, cleanup, nil
}
