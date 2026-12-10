package assistant

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type rejectedAttachmentReader struct{}

func (rejectedAttachmentReader) Read([]byte) (int, error) {
	panic("rejected name must not prepare content")
}

func TestNewImportNameAlwaysFitsOriginalReferenceWithoutTruncation(t *testing.T) {
	_, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	for _, name := range []string{strings.Repeat("a", 115), strings.Repeat("中", 85)} {
		file, err := r.WriteFile(ctx, c.ID, "imports", name, strings.NewReader("owned attachment"), "")
		if err != nil || file.Name != name {
			t.Fatal(file, err)
		}
		ref := protocol.AssistantReference{ID: "file:" + name, Application: "会话文件", Name: name, Value: "1 KiB", Source: "imports"}
		if err = validateReferences([]protocol.AssistantReference{ref}); err != nil {
			t.Fatal("accepted import could not become reference", err)
		}
		current, err := r.Detail(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		input, _ := json.Marshal(protocol.ConversationMessageIn{ExpectedRevision: revision(current.Conversation.Revision), Role: "user", Content: "使用附件", References: []protocol.AssistantReference{ref}})
		if _, err = r.Invoke(ctx, "assistant.message", protocol.AssistantRequest{ConversationID: c.ID, Input: input}); err != nil {
			t.Fatal("reference normalization rejected accepted import", err)
		}
	}
	for _, long := range []string{strings.Repeat("x", 116), strings.Repeat("中", 86), strings.Repeat("x", 256)} {
		_, err := r.WriteFile(ctx, c.ID, "imports", long, rejectedAttachmentReader{}, "")
		requireCode(t, err, "attachment_name_too_long")
		if len(long) <= 255 {
			if _, err = os.Stat(filepath.Join(root, "workspaces", c.ID, "imports", long)); !os.IsNotExist(err) {
				t.Fatal("unreferenceable import published", err)
			}
		}
	}
}

func TestExistingSourceLongImportNameRemainsReadableAndSHAEditable(t *testing.T) {
	_, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	name := strings.Repeat("legacy", 30) + ".txt"
	dir := filepath.Join(root, "workspaces", c.ID, "imports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Explicit source migration preserves the original name, not the new-import
	// path. No upload normalization or silent rename is performed on old files.
	if err := os.WriteFile(filepath.Join(dir, name), []byte("original long-name bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	file, info, err := r.OpenFile(ctx, c.ID, "imports", name)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(file)
	file.Close()
	if string(data) != "original long-name bytes" || info.Name != name {
		t.Fatal(info, string(data))
	}
	if _, err = r.WriteFile(ctx, c.ID, "imports", name, strings.NewReader("updated explicitly"), info.SHA256); err != nil {
		t.Fatal("old file lost SHA update support", err)
	}
	listing, err := r.FileList(ctx, c.ID)
	if err != nil || len(listing) != 1 || listing[0].Name != name {
		t.Fatal("old full name hidden", listing, err)
	}
}
