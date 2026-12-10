package mediatools

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

type VerifiedClip struct {
	File        *os.File
	Bytes       int64
	Duration    int64
	Difference  int64
	Correlation float64
	SHA         string
	cleanup     func()
}

func (c *VerifiedClip) Close() error {
	if c == nil {
		return nil
	}
	var err error
	if c.File != nil {
		err = c.File.Close()
		c.File = nil
	}
	if c.cleanup != nil {
		c.cleanup()
		c.cleanup = nil
	}
	return err
}

// VerifiedAACClip cuts an owned original and verifies both encoded duration and
// content before returning private output. Thresholds remain caller policy.
// Native tools share the app's two-slot budget; every invocation is bounded and
// cancellation terminates its process group. No shell or network URL is used.
func (t Tools) VerifiedAACClip(ctx context.Context, source *os.File, staging string, start, end, maxDifference int64, minCorrelation float64) (*VerifiedClip, error) {
	if t.FFmpeg == "" || t.FFprobe == "" {
		return nil, fault.New(503, "media_tool_unavailable", "音频处理工具尚未安装")
	}
	if source == nil || start < 0 || end <= start || end-start > 3600000 || maxDifference < 0 || maxDifference > 1000 || math.IsNaN(minCorrelation) || minCorrelation < -1 || minCorrelation > 1 {
		return nil, fault.New(422, "clip_failed", "音频裁切或验证范围无效")
	}
	originalInfo, err := source.Stat()
	if err != nil || !originalInfo.Mode().IsRegular() || originalInfo.Size() < 1 || originalInfo.Size() > 8<<30 {
		return nil, fault.New(422, "clip_failed", "音频原件不可用")
	}
	offset, err := source.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	defer source.Seek(offset, io.SeekStart)
	if _, err := privatefile.CheckRoot(staging); err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp(staging, "verified-audio-*")
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = os.RemoveAll(directory) }
	failed := true
	defer func() {
		if failed {
			cleanup()
		}
	}()
	output := filepath.Join(directory, "clip.m4a")
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	_, err = runNative(ctx, process.Options{Executable: t.FFmpeg, Args: []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-n", "-protocol_whitelist", "file,pipe,fd", "-i", "/dev/fd/3", "-vn", "-af", "atrim=start=" + milliseconds(start) + ":end=" + milliseconds(end) + ",asetpts=PTS-STARTPTS", "-c:a", "aac", "-b:a", "128k", "-movflags", "+faststart", output}, Files: []*os.File{source}, Timeout: 120 * time.Second})
	if err != nil {
		return nil, clipError(ctx, err)
	}
	if err := os.Chmod(output, 0600); err != nil {
		return nil, err
	}
	file, err := os.Open(output)
	if err != nil {
		return nil, err
	}
	defer func() {
		if failed {
			file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 200<<20 {
		return nil, fault.New(422, "clip_failed", "音频切片超过容量或不可用")
	}
	actual, err := t.Duration(ctx, file)
	if err != nil {
		return nil, err
	}
	difference := actual - (end - start)
	if difference < 0 {
		difference = -difference
	}
	if difference > maxDifference {
		return nil, fault.New(422, "clip_duration_mismatch", "音频切片时长误差超过要求")
	}
	left, err := t.audioEnvelope(ctx, source, &start, &end)
	if err != nil {
		return nil, err
	}
	right, err := t.audioEnvelope(ctx, file, nil, nil)
	if err != nil {
		return nil, err
	}
	correlation := envelopeCorrelation(left, right)
	if correlation < minCorrelation {
		return nil, fault.New(422, "clip_content_mismatch", "音频切片与原片段内容不符")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	digest := sha256.New()
	if _, err := io.CopyBuffer(digest, file, make([]byte, 128<<10)); err != nil {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	failed = false
	return &VerifiedClip{File: file, Bytes: info.Size(), Duration: actual, Difference: difference, Correlation: correlation, SHA: hex.EncodeToString(digest.Sum(nil)), cleanup: cleanup}, nil
}
func clipError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fault.New(422, "clip_failed", "音频处理失败，请检查本地媒体环境")
}
func (t Tools) audioEnvelope(ctx context.Context, file *os.File, start, end *int64) ([]float64, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "file,pipe,fd"}
	if start != nil {
		args = append(args, "-ss", milliseconds(*start))
	}
	if end != nil {
		args = append(args, "-to", milliseconds(*end))
	}
	args = append(args, "-i", "/dev/fd/3", "-vn", "-ac", "1", "-ar", "8000", "-f", "s16le", "pipe:1")
	result, err := runNative(ctx, process.Options{Executable: t.FFmpeg, Args: args, Files: []*os.File{file}, MaxStdout: 64 << 20, Timeout: 120 * time.Second})
	if err != nil {
		return nil, clipError(ctx, err)
	}
	return pcmEnvelope(result.Output), nil
}
func pcmEnvelope(pcm []byte) []float64 {
	out := make([]float64, 0, len(pcm)/320)
	sum := compensatedSum{}
	count := 0
	for i := 0; i+1 < len(pcm); i += 2 {
		sample := float64(int16(binary.LittleEndian.Uint16(pcm[i:i+2]))) / 32768
		sum.add(sample * sample)
		count++
		if count == 160 {
			out = append(out, math.Sqrt(sum.value()/160))
			sum = compensatedSum{}
			count = 0
		}
	}
	return out
}
func envelopeCorrelation(left, right []float64) float64 {
	best := -1.0
	for lag := -5; lag <= 5; lag++ {
		l, r := max(0, lag), max(0, -lag)
		length := min(len(left)-l, len(right)-r)
		if length < 10 {
			continue
		}
		leftSum, rightSum := compensatedSum{}, compensatedSum{}
		for index := range length {
			leftSum.add(left[l+index])
			rightSum.add(right[r+index])
		}
		lm, rm := leftSum.value()/float64(length), rightSum.value()/float64(length)
		numerator, le, re := compensatedSum{}, compensatedSum{}, compensatedSum{}
		for index := range length {
			x, y := left[l+index]-lm, right[r+index]-rm
			numerator.add(x * y)
			le.add(x * x)
			re.add(y * y)
		}
		denominator := math.Sqrt(le.value() * re.value())
		if denominator > 0 {
			best = math.Max(best, numerator.value()/denominator)
		}
	}
	return best
}

// Neumaier compensation matches the provider's CPython 3.13 float sum.
// A naive sum can turn a constant envelope into tiny nonzero variance.
// Reference: https://github.com/python/cpython/blob/v3.13.15/Python/bltinmodule.c#L2528
type compensatedSum struct{ high, low float64 }

func (s *compensatedSum) add(value float64) {
	next := s.high + value
	if math.Abs(s.high) >= math.Abs(value) {
		s.low += (s.high - next) + value
	} else {
		s.low += (value - next) + s.high
	}
	s.high = next
}
func (s compensatedSum) value() float64 {
	if s.low != 0 && !math.IsInf(s.low, 0) && !math.IsNaN(s.low) {
		return s.high + s.low
	}
	return s.high
}
