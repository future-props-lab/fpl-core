package codeagents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

const maxAgentImageBytes int64 = 50 << 20

type ImageProcessor interface {
	ImageAvailable() bool
	InspectGeneratedImage(context.Context, io.Reader, int64) (protocol.AssistantImageMetadata, error)
	PreviewImage(context.Context, io.Reader, int64) (protocol.AssistantImagePart, error)
}

func (r *Runtime) Images() ImageProcessor {
	p, ok := r.probe.(ImageProcessor)
	if !ok || !p.ImageAvailable() {
		return nil
	}
	return p
}

type imageCount struct {
	io.Reader
	n int64
}

func (r *imageCount) Read(data []byte) (int, error) {
	n, err := r.Reader.Read(data)
	r.n += int64(n)
	return n, err
}

func (p ProcessProbe) ImageAvailable() bool {
	if !p.Available() {
		return false
	}
	info, err := os.Lstat(filepath.Join(filepath.Dir(p.Script), "images.py"))
	return err == nil && info.Mode().IsRegular()
}

func (p ProcessProbe) processImage(ctx context.Context, input io.Reader, size int64, preview bool) (protocol.AssistantImageMetadata, *protocol.AssistantImagePart, error) {
	var empty protocol.AssistantImageMetadata
	if input == nil || size <= 0 || size > maxAgentImageBytes {
		return empty, nil, fault.New(422, "invalid_generated_image", "图片为空或超过 50 MiB")
	}
	if !p.ImageAvailable() {
		return empty, nil, fault.New(503, "image_engine_unavailable", "图片解码适配器不可用")
	}
	operation := "inspect"
	if preview {
		operation = "preview"
	}
	header, err := json.Marshal(map[string]any{"schema_version": 1, "operation": operation, "bytes": size})
	if err != nil {
		return empty, nil, err
	}
	header = append(header, '\n')
	digest := sha256.New()
	reader := &imageCount{Reader: io.TeeReader(io.LimitReader(input, size+1), digest)}
	result, err := process.Run(ctx, process.Options{Executable: p.Python, Args: []string{"-I", filepath.Join(filepath.Dir(p.Script), "images.py")}, Input: io.MultiReader(bytes.NewReader(header), reader), Env: []string{"PYTHONDONTWRITEBYTECODE=1", "PYTHONUNBUFFERED=1"}, MaxStdout: 2 << 20, Timeout: 15 * time.Second})
	if err != nil {
		if ctx.Err() != nil {
			return empty, nil, ctx.Err()
		}
		return empty, nil, fault.New(503, "image_engine_unavailable", "图片解码未完成，没有发布原件回执")
	}
	var envelope struct {
		Schema int    `json:"schema_version"`
		Error  string `json:"error"`
		Result struct {
			Metadata protocol.AssistantImageMetadata `json:"metadata"`
			Preview  *protocol.AssistantImagePart    `json:"preview"`
		} `json:"result"`
	}
	decoder := json.NewDecoder(bytes.NewReader(result.Output))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&envelope) != nil || decoder.Decode(new(any)) != io.EOF || envelope.Schema != 1 {
		return empty, nil, fault.New(503, "image_engine_unavailable", "图片解码回执无效")
	}
	if envelope.Error != "" {
		if envelope.Error == "invalid_generated_image" || envelope.Error == "unsupported_file" {
			return empty, nil, fault.New(422, envelope.Error, "图片无法解码或超过限制")
		}
		return empty, nil, fault.New(503, "image_engine_unavailable", "图片解码适配器不可用")
	}
	meta := envelope.Result.Metadata
	if reader.n != size || meta.Bytes != size || meta.SHA256 != hex.EncodeToString(digest.Sum(nil)) || meta.Width <= 0 || meta.Height <= 0 || meta.Height > 40_000_000 || meta.Width > 40_000_000/meta.Height {
		return empty, nil, fault.New(503, "image_engine_unavailable", "图片原件和解码回执不一致")
	}
	if !preview {
		if !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, meta.MIME) || envelope.Result.Preview != nil {
			return empty, nil, fault.New(503, "image_engine_unavailable", "生成图片格式回执无效")
		}
		return meta, nil, nil
	}
	part := envelope.Result.Preview
	if part == nil || part.Type != "image" || !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, part.MIME) || len(part.Data) > base64.StdEncoding.EncodedLen(1<<20) {
		return empty, nil, fault.New(503, "image_engine_unavailable", "图片预览回执无效")
	}
	data, err := base64.StdEncoding.DecodeString(part.Data)
	if err != nil || len(data) == 0 || len(data) > 1<<20 {
		return empty, nil, fault.New(503, "image_engine_unavailable", "图片预览字节无效")
	}
	return meta, part, nil
}

func (p ProcessProbe) InspectGeneratedImage(ctx context.Context, input io.Reader, size int64) (protocol.AssistantImageMetadata, error) {
	meta, _, err := p.processImage(ctx, input, size, false)
	return meta, err
}
func (p ProcessProbe) PreviewImage(ctx context.Context, input io.Reader, size int64) (protocol.AssistantImagePart, error) {
	_, part, err := p.processImage(ctx, input, size, true)
	if err != nil {
		return protocol.AssistantImagePart{}, err
	}
	return *part, nil
}
