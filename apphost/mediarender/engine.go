package mediarender

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

// PythonEngine uses only explicit deployment configuration. Caller input never
// supplies a command, environment override, executable, working dir or path.
type PythonEngine struct{ Python, Script string }

func (e PythonEngine) Thumbnail(ctx context.Context, source io.ReaderAt, size int64, width int) (Image, error) {
	return e.render(ctx, "thumbnail", source, size, width)
}

// VideoCover encodes the already bounded PNG selected by the owned FFmpeg
// process. It does not run a tool or select a video frame itself.
func (e PythonEngine) VideoCover(ctx context.Context, source io.ReaderAt, size int64, width int) (Image, error) {
	return e.render(ctx, "video_cover", source, size, width)
}
func (e PythonEngine) render(ctx context.Context, operation string, source io.ReaderAt, size int64, width int) (Image, error) {
	var out Image
	if !filepath.IsAbs(e.Python) || !filepath.IsAbs(e.Script) {
		return out, fault.New(503, "media_engine_unavailable", "图片预览引擎尚未配置")
	}
	if source == nil || size <= 0 || size > MaxOriginalBytes {
		return out, unsupported()
	}
	if err := (Variant{width, 1}).Validate(); err != nil {
		return out, err
	}
	header, _ := json.Marshal(map[string]any{"schema_version": 1, "operation": operation, "bytes": size, "size": width})
	run, err := process.Run(ctx, process.Options{Executable: e.Python, Args: []string{"-I", "-B", e.Script}, Input: io.MultiReader(bytes.NewReader(append(header, '\n')), contextReader{ctx, io.NewSectionReader(source, 0, size)}), MaxStdout: 24 << 20, Timeout: 30 * time.Second})
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, fault.New(503, "media_engine_unavailable", "图片预览引擎暂时不可用")
	}
	var response struct {
		SchemaVersion int    `json:"schema_version"`
		Error         string `json:"error,omitempty"`
		Content       []byte `json:"content,omitempty"`
		SHA256        string `json:"sha256,omitempty"`
		Width         int    `json:"width,omitempty"`
		Height        int    `json:"height,omitempty"`
	}
	d := json.NewDecoder(bytes.NewReader(run.Output))
	d.DisallowUnknownFields()
	if d.Decode(&response) != nil || d.Decode(new(any)) != io.EOF || response.SchemaVersion != 1 {
		return out, fault.New(503, "media_engine_invalid", "图片预览引擎结果无效")
	}
	if response.Error != "" {
		if response.Error == "media_engine_unavailable" {
			return out, fault.New(503, "media_engine_unavailable", "图片预览引擎暂时不可用")
		}
		if response.Error == "preview_failed" {
			return out, videoPreviewFailed()
		}
		if response.Error == "thumbnail_too_large" {
			return out, fault.New(422, "thumbnail_too_large", "图片超过缩略图解码限制")
		}
		return out, unsupported()
	}
	return Image{response.Content, response.SHA256, response.Width, response.Height}, nil
}
