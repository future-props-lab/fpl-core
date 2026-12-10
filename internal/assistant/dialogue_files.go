package assistant

import (
	"context"
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type ImagePreviewer interface {
	PreviewImage(context.Context, io.Reader, int64) (protocol.AssistantImagePart, error)
}

// ReadToolFile preserves the original 1 MiB text/preview contract. Full downloads
// stay in the streaming API, and decoding receives bytes rather than a path.
func (r Records) ReadToolFile(ctx context.Context, conversation, kind, name string, preview ImagePreviewer) (json.RawMessage, error) {
	file, info, err := r.OpenFile(ctx, conversation, kind, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if dialogueImageExtension(name) {
		if preview == nil {
			return nil, fault.New(503, "image_engine_unavailable", "图片预览解码端口未连接")
		}
		part, err := preview.PreviewImage(ctx, file, info.Bytes)
		if err != nil {
			return nil, err
		}
		if err = r.authorizeMutation(ctx); err != nil {
			return nil, err
		}
		return json.Marshal([]protocol.AssistantImagePart{part})
	}
	if info.Bytes > 1<<20 {
		return nil, fault.New(422, "file_too_large", "文件过大，请使用文件下载接口")
	}
	data, err := io.ReadAll(io.LimitReader(imageInputReader{ctx, file}, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Bytes {
		return nil, fault.New(409, "file_changed", "文件在读取期间改变")
	}
	if !utf8.Valid(data) {
		return nil, fault.New(422, "unsupported_file", "文件不是 UTF-8 文本")
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"content": string(data)})
}
