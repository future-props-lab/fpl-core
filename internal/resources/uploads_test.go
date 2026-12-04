package resources

import (
	"context"
	"encoding/base64"
	"io"
	"testing"
)

func TestResumableUploadAndFinishedReceipt(t *testing.T) {
	l, _ := libraryFixture(t)
	ctx := context.Background()
	started, err := l.Begin(ctx, "test.txt", "text/plain", "application:notes", 6)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(ctx, started.ID, "another-app", 0, []byte("abc")); err == nil {
		t.Fatal("other app changed upload")
	}
	if _, err := l.Append(ctx, started.ID, "application:notes", 0, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(ctx, started.ID, "application:notes", 0, []byte("abc")); err != nil {
		t.Fatal("replayed chunk failed", err)
	}
	if _, err := l.Append(ctx, started.ID, "application:notes", 0, []byte("xyz")); err == nil {
		t.Fatal("changed chunk accepted")
	}
	if _, err := l.Finish(ctx, started.ID, "application:notes"); err == nil {
		t.Fatal("incomplete upload finalized")
	}
	if _, err := l.Append(ctx, started.ID, "application:notes", 3, []byte("def")); err != nil {
		t.Fatal(err)
	}
	r, err := l.Finish(ctx, started.ID, "application:notes")
	if err != nil {
		t.Fatal(err)
	}
	again, err := l.Finish(ctx, started.ID, "application:notes")
	if err != nil || again != r {
		t.Fatal("completed upload duplicated", err)
	}
	status, err := l.UploadStatus(ctx, started.ID, "application:notes")
	if err != nil || !status.Completed || status.Offset != 6 {
		t.Fatal("completed receipt unavailable", err)
	}
	f, _, err := l.Content(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(data) != "abcdef" {
		t.Fatal("upload content changed", err)
	}
	chunk, err := l.Chunk(ctx, r.ID, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(chunk.Data)
	if err != nil || string(decoded) != "cde" || chunk.NextOffset != 5 || chunk.EOF {
		t.Fatal("chunk range changed", err, chunk)
	}
	if aborted, err := l.Abort(ctx, started.ID, "application:notes"); err != nil || aborted {
		t.Fatal("completed artifact was aborted", err)
	}
}
