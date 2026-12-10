package client

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
)

// CopyResource bounds memory to one chunk and checks every receipt plus the
// complete immutable hash. The caller owns and discards partial output on error.
func (c *Client) CopyResource(ctx context.Context, session string, expected protocol.Resource, maximum int64, output io.Writer) error {
	if expected.ID == "" || expected.ByteSize < 0 || expected.ByteSize > maximum || maximum < 0 || maximum > 256<<20 {
		return fmt.Errorf("资源大小或读取范围无效")
	}
	hash := sha256.New()
	destination := io.MultiWriter(output, hash)
	for offset := int64(0); offset < expected.ByteSize; {
		chunk, err := c.ResourceChunk(ctx, session, expected.ID, offset, 1<<20)
		if err != nil {
			return err
		}
		if chunk.Resource != expected || chunk.Offset != offset || chunk.NextOffset <= offset || chunk.NextOffset > expected.ByteSize || chunk.EOF != (chunk.NextOffset == expected.ByteSize) {
			return fmt.Errorf("资源分段回执与原内容不匹配")
		}
		data, err := base64.StdEncoding.Strict().DecodeString(chunk.Data)
		if err != nil || int64(len(data)) != chunk.NextOffset-offset || len(data) > 1<<20 {
			return fmt.Errorf("资源分段内容无效")
		}
		if _, err := destination.Write(data); err != nil {
			return err
		}
		offset = chunk.NextOffset
	}
	if hex.EncodeToString(hash.Sum(nil)) != expected.SHA256 {
		return fmt.Errorf("资源摘要核对失败")
	}
	return nil
}
