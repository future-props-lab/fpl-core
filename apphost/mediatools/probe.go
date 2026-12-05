package mediatools

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"math"
	"os"
	"strconv"
	"time"
)

// All embedded media operations share the process budget within this app.
var nativeSlots = make(chan struct{}, 2)

func runNative(ctx context.Context, options process.Options) (process.Result, error) {
	if options.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, options.Timeout)
		defer cancel()
	}
	select {
	case nativeSlots <- struct{}{}:
		defer func() { <-nativeSlots }()
	case <-ctx.Done():
		return process.Result{}, ctx.Err()
	}
	return process.Run(ctx, options)
}

type Inspection struct {
	Width    *int64 `json:"width"`
	Height   *int64 `json:"height"`
	Duration *int64 `json:"duration_ms"`
}

// Inspect reads only an already owned original FD. Signature-valid legacy media
// with unreadable tags keeps nullable metadata instead of losing its original.
func (t Tools) Inspect(ctx context.Context, source *os.File, kind string) (Inspection, error) {
	var result Inspection
	if kind != "image" && kind != "audio" && kind != "video" {
		return result, nil
	}
	if source == nil {
		return result, fault.New(422, "media_metadata_invalid", "媒体原文件不可用")
	}
	if t.FFprobe == "" {
		return result, fault.New(503, "media_tool_unavailable", "媒体检查工具尚未安装")
	}
	output, err := runNative(ctx, process.Options{Executable: t.FFprobe, Args: []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-probesize", "5000000", "-analyzeduration", "5000000", "-show_entries", "format=duration:stream=codec_type,width,height", "-of", "json", "/dev/fd/3"}, Files: []*os.File{source}, MaxStdout: 64 << 10, Timeout: 30 * time.Second})
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return result, err
		}
		if output.ExitCode == 0 {
			return result, fault.New(503, "media_tool_unavailable", "媒体检查工具执行失败")
		}
		return result, nil
	}
	var value struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Type   string `json:"codec_type"`
			Width  int64  `json:"width"`
			Height int64  `json:"height"`
		} `json:"streams"`
	}
	if json.Unmarshal(output.Output, &value) != nil {
		return result, nil
	}
	if kind == "image" {
		for _, stream := range value.Streams {
			if stream.Type == "video" && stream.Width > 0 && stream.Height > 0 {
				width, height := stream.Width, stream.Height
				result.Width, result.Height = &width, &height
				break
			}
		}
		return result, nil
	}
	seconds, err := strconv.ParseFloat(value.Format.Duration, 64)
	if err == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) && seconds < float64(math.MaxInt64)/1000 {
		milliseconds := int64(math.Max(0, math.RoundToEven(seconds*1000)))
		result.Duration = &milliseconds
	}
	return result, nil
}
