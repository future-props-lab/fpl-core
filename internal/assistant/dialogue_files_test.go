package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type previewFunc func(context.Context, io.Reader, int64) (protocol.AssistantImagePart, error)

func (p previewFunc) PreviewImage(ctx context.Context, r io.Reader, n int64) (protocol.AssistantImagePart, error) {
	return p(ctx, r, n)
}

func TestToolFileReadsOriginalBoundedUTF8AndRechecksAfterImageDecode(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	for name, content := range map[string]string{"text.txt": "中文\n原样正文", "large.txt": strings.Repeat("x", (1<<20)+1), "binary.bin": "\xff\xfe", "image.png": "synthetic image bytes"} {
		if _, err := r.WriteFile(ctx, c.ID, "imports", name, strings.NewReader(content), ""); err != nil {
			t.Fatal(err)
		}
	}
	value, err := r.ReadToolFile(ctx, c.ID, "imports", "text.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Content string `json:"content"`
	}
	json.Unmarshal(value, &body)
	if body.Content != "中文\n原样正文" {
		t.Fatal(body.Content)
	}
	_, err = r.ReadToolFile(ctx, c.ID, "imports", "large.txt", nil)
	requireCode(t, err, "file_too_large")
	_, err = r.ReadToolFile(ctx, c.ID, "imports", "binary.bin", nil)
	requireCode(t, err, "unsupported_file")
	_, err = r.ReadToolFile(ctx, c.ID, "imports", "image.png", nil)
	requireCode(t, err, "image_engine_unavailable")
	decoded := false
	reader := r.WithAuthorization(func(context.Context) error {
		if decoded {
			return fmt.Errorf("synthetic grant revoked while decoding")
		}
		return nil
	})
	_, err = reader.ReadToolFile(ctx, c.ID, "imports", "image.png", previewFunc(func(context.Context, io.Reader, int64) (protocol.AssistantImagePart, error) {
		decoded = true
		return protocol.AssistantImagePart{Type: "image", Data: "AA==", MIME: "image/png"}, nil
	}))
	if err == nil {
		t.Fatal("late revoked image preview returned")
	}
}
