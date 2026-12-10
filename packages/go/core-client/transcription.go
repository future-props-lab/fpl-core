package client

import (
	"bytes"
	"context"
	"fmt"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) TranscriptionSource(ctx context.Context, session, id string) (protocol.TranscriptionSource, error) {
	var result protocol.TranscriptionSource
	err := c.call(ctx, session, "transcription.source", map[string]string{"id": id}, &result)
	return result, err
}

// ResourceBytes is the bounded in-memory convenience form of CopyResource.
func (c *Client) ResourceBytes(ctx context.Context, session string, expected protocol.Resource, maximum int64) ([]byte, error) {
	if expected.ByteSize < 1 {
		return nil, fmt.Errorf("资源大小或读取范围无效")
	}
	var output bytes.Buffer
	if err := c.CopyResource(ctx, session, expected, maximum, &output); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
