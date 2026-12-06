package mediarender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// VideoInfo describes declarations in the original, not visual transparency quality.
type VideoInfo struct {
	Container    *string `json:"container"`
	Codec        *string `json:"codec"`
	PixelFormat  *string `json:"pixel_format"`
	AlphaChannel string  `json:"alpha_channel"`
}
type videoInspector interface {
	InspectVideo(context.Context, io.ReaderAt, int64) (VideoInfo, string, error)
}

func infoUnavailable() error {
	return fault.New(503, "media_info_unavailable", "视频格式信息暂时无法读取")
}

// VideoInfo borrows the owning application's authorized source and revalidates
// both its full bytes and live access after potentially slow inspection.
func (r *Renderer) VideoInfo(ctx context.Context, s Source) (VideoInfo, error) {
	var out VideoInfo
	if r == nil || s.File == nil || s.Owner == "" || s.AssetID == "" || s.Revision < 0 || s.Revalidate == nil {
		return out, fault.New(403, "media_source_required", "需要已授权的原件来源")
	}
	if s.Kind != "video" || !supportedThumbnailSource(s.Kind, s.MIME) {
		return out, fault.New(422, "media_info_unsupported", "此素材不是支持的视频原件")
	}
	if s.ByteSize <= 0 || s.ByteSize > MaxOriginalBytes {
		return out, fault.New(413, "file_too_large", "文件超过处理大小限制")
	}
	if err := s.Revalidate(ctx); err != nil {
		return out, err
	}
	before, err := s.File.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != s.ByteSize {
		return out, integrity()
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return out, ctx.Err()
	}
	sha, err := digest(ctx, s.File, s.ByteSize)
	if err != nil {
		return out, err
	}
	if err = unchanged(s.File, before); err != nil {
		return out, err
	}
	engine, ok := r.video.(videoInspector)
	if !ok {
		return out, infoUnavailable()
	}
	result, copiedSHA, err := engine.InspectVideo(ctx, s.File, s.ByteSize)
	if err != nil {
		return out, err
	}
	if copiedSHA != sha {
		return out, integrity()
	}
	if result.AlphaChannel != "present" && result.AlphaChannel != "absent" && result.AlphaChannel != "unknown" {
		return out, infoUnavailable()
	}
	if err = unchanged(s.File, before); err != nil {
		return out, err
	}
	if err = s.Revalidate(ctx); err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if err = unchanged(s.File, before); err != nil {
		return out, err
	}
	return result, nil
}

// InspectVideo runs only the explicitly deployed sibling ffprobe. Inputs are
// private bounded copies, never a caller-selected path, URL, tool, or argument.
func (e VideoEngine) InspectVideo(ctx context.Context, source io.ReaderAt, size int64) (VideoInfo, string, error) {
	var out VideoInfo
	if !filepath.IsAbs(e.FFmpeg) || source == nil || size <= 0 || size > MaxOriginalBytes {
		return out, "", infoUnavailable()
	}
	tool := filepath.Join(filepath.Dir(e.FFmpeg), "ffprobe")
	stat, err := os.Stat(tool)
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0111 == 0 {
		return out, "", infoUnavailable()
	}
	demuxer, err := videoDemuxer(source, size)
	if err != nil {
		return out, "", err
	}
	allocated, err := os.MkdirTemp("", "fpl-media-info-")
	if err != nil {
		return out, "", infoUnavailable()
	}
	clean := true
	defer func() {
		if clean {
			os.RemoveAll(allocated)
		}
	}()
	directory, err := filepath.EvalSymlinks(allocated)
	if err != nil {
		return out, "", infoUnavailable()
	}
	if _, err = privatefile.CheckRoot(directory); err != nil {
		return out, "", infoUnavailable()
	}
	file, err := os.OpenFile(filepath.Join(directory, "original"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return out, "", infoUnavailable()
	}
	hash := sha256.New()
	n, copyErr := io.CopyBuffer(io.MultiWriter(file, hash), contextReader{ctx, io.NewSectionReader(source, 0, size)}, make([]byte, 64<<10))
	if copyErr == nil {
		copyErr = file.Sync()
	}
	closeErr := file.Close()
	if copyErr != nil {
		return out, "", copyErr
	}
	if closeErr != nil || n != size {
		return out, "", integrity()
	}
	run := e.runTool
	if run == nil {
		run = runVideoTool
	}
	data, confirmed, err := run(ctx, tool, []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-f", demuxer, "-show_entries", "format=format_name:format_tags=major_brand:stream=codec_type,codec_name,pix_fmt:stream_tags=alpha_mode", "-of", "json", file.Name()})
	if !confirmed {
		clean = false
		return out, "", err
	}
	if err != nil {
		if ctx.Err() != nil {
			return out, "", ctx.Err()
		}
		return out, "", infoUnavailable()
	}
	header := make([]byte, min(size, 512))
	if n, err := source.ReadAt(header, 0); n != len(header) || (err != nil && err != io.EOF) {
		return out, "", integrity()
	}
	out, err = decodeVideoInfo(data, header)
	return out, hex.EncodeToString(hash.Sum(nil)), err
}
func decodeVideoInfo(raw, header []byte) (VideoInfo, error) {
	var data struct {
		Streams []struct {
			Kind  string            `json:"codec_type"`
			Codec *string           `json:"codec_name"`
			Pixel *string           `json:"pix_fmt"`
			Tags  map[string]string `json:"tags"`
		} `json:"streams"`
		Format struct {
			Name string            `json:"format_name"`
			Tags map[string]string `json:"tags"`
		} `json:"format"`
	}
	if len(raw) > 1<<20 || json.Unmarshal(raw, &data) != nil {
		return VideoInfo{}, infoUnavailable()
	}
	out := VideoInfo{AlphaChannel: "unknown"}
	name := data.Format.Name
	if strings.Contains(name, "matroska") {
		name = "Matroska / WebM"
		switch string(ebmlDocumentType(header)) {
		case "webm":
			name = "WebM"
		case "matroska":
			name = "Matroska"
		}
	} else if strings.Contains(name, "mov") {
		name = "MP4"
		if strings.TrimSpace(data.Format.Tags["major_brand"]) == "qt" {
			name = "MOV"
		}
	}
	if name != "" {
		out.Container = &name
	}
	for _, stream := range data.Streams {
		if stream.Kind != "video" {
			continue
		}
		out.Codec = stream.Codec
		out.PixelFormat = stream.Pixel
		pixel := ""
		if stream.Pixel != nil {
			pixel = *stream.Pixel
		}
		tagged := false
		for k, v := range stream.Tags {
			if strings.EqualFold(k, "alpha_mode") && v == "1" {
				tagged = true
			}
		}
		if tagged || hasPrefix(pixel, "yuva", "gbrap", "rgba", "bgra", "argb", "abgr", "ya8", "ya16") {
			out.AlphaChannel = "present"
		} else if hasPrefix(pixel, "yuv", "yuvj", "gbrp", "rgb", "bgr", "gray", "nv12", "p010") {
			out.AlphaChannel = "absent"
		}
		break
	}
	return out, nil
}
func hasPrefix(value string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(value, p) {
			return true
		}
	}
	return false
}
func ebmlDocumentType(header []byte) []byte {
	p := bytes.Index(header, []byte{0x42, 0x82})
	if p < 0 || p+2 >= len(header) {
		return nil
	}
	first := header[p+2]
	if first == 0 {
		return nil
	}
	width := 1
	mask := byte(0x80)
	for first&mask == 0 {
		width++
		mask >>= 1
	}
	end := p + 2 + width
	if end > len(header) {
		return nil
	}
	size := int(first & (mask - 1))
	for _, b := range header[p+3 : end] {
		size = size<<8 | int(b)
	}
	if size > len(header)-end {
		return nil
	}
	return header[end : end+size]
}
