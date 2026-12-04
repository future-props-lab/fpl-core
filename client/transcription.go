package client

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/future-props-lab/fpl-core/protocol"
)

func (c *Client) TranscriptionSource(ctx context.Context, session, id string) (protocol.TranscriptionSource, error) {
	var result protocol.TranscriptionSource
	err := c.call(ctx, session, "transcription.source", map[string]string{"id": id}, &result)
	return result, err
}

// ResourceBytes performs bounded, read-only chunk requests and verifies the complete immutable identity.
func (c *Client) ResourceBytes(ctx context.Context, session string, expected protocol.Resource, maximum int64) ([]byte, error) {
	if expected.ID == "" || expected.ByteSize < 1 || expected.ByteSize > maximum || maximum > 256<<20 {
		return nil, fmt.Errorf("资源大小或读取范围无效")
	}
	output := make([]byte, 0, int(expected.ByteSize))
	offset := int64(0)
	for offset < expected.ByteSize {
		chunk, err := c.ResourceChunk(ctx, session, expected.ID, offset, 1<<20)
		if err != nil {
			return nil, err
		}
		if chunk.Resource != expected || chunk.Offset != offset || chunk.NextOffset <= offset || chunk.NextOffset > expected.ByteSize {
			return nil, fmt.Errorf("资源分段回执与原内容不匹配")
		}
		data, err := base64.StdEncoding.Strict().DecodeString(chunk.Data)
		if err != nil || int64(len(data)) != chunk.NextOffset-offset || int64(len(data)) > 1<<20 {
			return nil, fmt.Errorf("资源分段内容无效")
		}
		output = append(output, data...)
		offset = chunk.NextOffset
		if chunk.EOF != (offset == expected.ByteSize) {
			return nil, fmt.Errorf("资源分段结束标记无效")
		}
	}
	sum := sha256.Sum256(output)
	if hex.EncodeToString(sum[:]) != expected.SHA256 {
		return nil, fmt.Errorf("资源摘要核对失败")
	}
	return output, nil
}
