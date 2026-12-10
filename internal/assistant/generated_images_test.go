package assistant

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type inspectorFunc func(context.Context, io.Reader, int64) (protocol.AssistantImageMetadata, error)

func (f inspectorFunc) InspectGeneratedImage(ctx context.Context, r io.Reader, n int64) (protocol.AssistantImageMetadata, error) {
	return f(ctx, r, n)
}
func fakeImageInspector(_ context.Context, r io.Reader, n int64) (protocol.AssistantImageMetadata, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return protocol.AssistantImageMetadata{}, err
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return protocol.AssistantImageMetadata{}, err
	}
	sum := sha256.Sum256(data)
	return protocol.AssistantImageMetadata{Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), MIME: "image/png", Width: int64(config.Width), Height: int64(config.Height)}, nil
}
func imageBytes(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	frame := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for y := range 2 {
		for x := range 4 {
			frame.SetNRGBA(x, y, c)
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, frame); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func imageRun(t *testing.T, r Records, c protocol.Conversation) OwnedRun {
	t.Helper()
	o, _, err := r.AdmitOwnedRun(context.Background(), c.ID, json.RawMessage(`{"agent_id":"codex","codex_image_generation":true}`), strings.Repeat("a", 64), "image-boot")
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestGeneratedImageConcurrentSaveHasOneOriginalAndDurableImageOnlyMessage(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := imageRun(t, r, c)
	data := imageBytes(t, color.NRGBA{R: 12, G: 34, B: 56, A: 255})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := o.SaveGeneratedImage(ctx, "native-item-中文", bytes.NewReader(data), int64(len(data)), inspectorFunc(fakeImageInspector)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	receipt, err := o.GeneratedImageReceipt(ctx, "native-item-中文")
	if err != nil || len(receipt) == 0 {
		t.Fatal(string(receipt), err)
	}
	var saved protocol.AssistantGeneratedImage
	if err = json.Unmarshal(receipt, &saved); err != nil {
		t.Fatal(err)
	}
	file, fact, err := r.OpenFile(ctx, c.ID, "outputs", saved.Name)
	if err != nil {
		t.Fatal(err)
	}
	original, err := io.ReadAll(file)
	file.Close()
	if err != nil || !bytes.Equal(data, original) || fact.SHA256 != saved.SHA256 {
		t.Fatal("saved original changed", fact, err)
	}
	if _, err = r.WriteFile(ctx, c.ID, "outputs", saved.Name, strings.NewReader("overwrite"), saved.SHA256); err == nil {
		t.Fatal("public writer changed immutable original")
	}
	changed := imageBytes(t, color.NRGBA{R: 90, G: 80, B: 70, A: 255})
	_, err = o.SaveGeneratedImage(ctx, "native-item-中文", bytes.NewReader(changed), int64(len(changed)), inspectorFunc(fakeImageInspector))
	requireCode(t, err, "image_receipt_conflict")
	detail, err := o.Finish(ctx, "completed", nil)
	if err != nil || len(detail.Events) != 1 || !strings.Contains(string(detail.Run), saved.Name) {
		t.Fatal(detail, err)
	}
	conversation, err := r.Detail(ctx, c.ID)
	if err != nil || len(conversation.Messages) != 1 || conversation.Messages[0].Content != "" || !strings.Contains(string(conversation.Messages[0].References), `file:outputs:`+saved.Name) {
		t.Fatal("image-only response lost its reference", conversation, err)
	}
	if prior, err := o.GeneratedImageReceipt(ctx, "native-item-中文"); err != nil || string(prior) != string(receipt) {
		t.Fatal("terminal receipt was not stable", err)
	}
}

func TestImageEventRollbackRetainsOriginalAndCanReconcileSameBytes(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := imageRun(t, r, c)
	data := imageBytes(t, color.NRGBA{B: 255, A: 255})
	if _, err := s.db.Exec(`CREATE TRIGGER image_event_failure BEFORE INSERT ON amadeus_run_events BEGIN SELECT RAISE(ABORT,'synthetic failed event'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := o.SaveGeneratedImage(ctx, "recover-original", bytes.NewReader(data), int64(len(data)), inspectorFunc(fakeImageInspector)); err == nil {
		t.Fatal("failed event reported success")
	}
	files, err := r.FileList(ctx, c.ID)
	if err != nil || len(files) != 1 {
		t.Fatal("unconfirmed immutable original was removed", files, err)
	}
	if receipt, err := o.GeneratedImageReceipt(ctx, "recover-original"); err != nil || receipt != nil {
		t.Fatal("uncommitted image event became a receipt", string(receipt), err)
	}
	detail, err := r.Run(ctx, c.ID, o.id)
	if err != nil || len(detail.Events) != 0 || !strings.Contains(string(detail.Run), `"generated_images":[]`) {
		t.Fatal(detail, err)
	}
	s.db.Exec(`DROP TRIGGER image_event_failure`)
	if _, err = o.SaveGeneratedImage(ctx, "recover-original", bytes.NewReader(data), int64(len(data)), inspectorFunc(fakeImageInspector)); err != nil {
		t.Fatal("same original could not reconcile", err)
	}
	if after, err := r.FileList(ctx, c.ID); err != nil || len(after) != 1 || after[0] != files[0] {
		t.Fatal("recovery rewrote/duplicated original", after, err)
	}
}

func TestGeneratedImageLateRevocationDoesNotPublishFalseReceipt(t *testing.T) {
	_, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := imageRun(t, r, c)
	data := imageBytes(t, color.NRGBA{A: 255})
	relative, _ := workspacePath(c.ID)
	o.records = o.records.WithAuthorization(func(context.Context) error {
		entries, _ := os.ReadDir(filepath.Join(root, relative, "outputs"))
		for _, entry := range entries {
			if generatedImageName.MatchString(entry.Name()) {
				return fmt.Errorf("synthetic revoked after original publication")
			}
		}
		return nil
	})
	if _, err := o.SaveGeneratedImage(ctx, "revoked", bytes.NewReader(data), int64(len(data)), inspectorFunc(fakeImageInspector)); err == nil {
		t.Fatal("late revoked image event published")
	}
	files, err := r.FileList(ctx, c.ID)
	if err != nil || len(files) != 1 {
		t.Fatal("unconfirmed original lost", files, err)
	}
	if receipt, err := o.imageReceipt(ctx, r.store.db, "revoked"); err != nil || receipt != nil {
		t.Fatal("revoked image has successful receipt", err)
	}
}

func TestGeneratedImageDecoderRunsOutsideTransactionsAndPauseStopsPublication(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := imageRun(t, r, c)
	data := imageBytes(t, color.NRGBA{A: 255})
	inspect := inspectorFunc(func(ctx context.Context, input io.Reader, n int64) (protocol.AssistantImageMetadata, error) {
		if _, err := r.Create(ctx); err != nil {
			return protocol.AssistantImageMetadata{}, err
		}
		if _, err := o.Ask(ctx, json.RawMessage(`{"tool_call_id":"pause","prompt":"等待回答"}`)); err != nil {
			return protocol.AssistantImageMetadata{}, err
		}
		return fakeImageInspector(ctx, input, n)
	})
	_, err := o.SaveGeneratedImage(ctx, "paused", bytes.NewReader(data), int64(len(data)), inspect)
	requireCode(t, err, "run_not_active")
	files, err := r.FileList(ctx, c.ID)
	if err != nil || len(files) != 0 {
		t.Fatal("paused image was published", files, err)
	}
}

func TestNativeCallbacksCannotForgeReservedImageOrInstructionReceipts(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := imageRun(t, r, c)
	for _, key := range []string{"instruction:input", imageKey("item")} {
		_, err := o.Append(ctx, event("assistant_delta", "fake ledger", key))
		requireCode(t, err, "reserved_event_key")
	}
}
