package mediatools

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeImageInspectionAndUnreadableLegacyMetadata(t *testing.T) {
	tools := Discover()
	if tools.FFprobe == "" {
		t.Skip("native media tool fixture unavailable")
	}
	root := t.TempDir()
	path := filepath.Join(root, "generated.png")
	output, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(output, image.NewRGBA(image.Rect(0, 0, 8, 4))); err != nil {
		output.Close()
		t.Fatal(err)
	}
	output.Close()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	metadata, err := tools.Inspect(context.Background(), file, "image")
	if err != nil || metadata.Width == nil || metadata.Height == nil || *metadata.Width != 8 || *metadata.Height != 4 || metadata.Duration != nil {
		t.Fatal("image metadata", metadata, err)
	}
	broken := filepath.Join(root, "legacy.wav")
	if err := os.WriteFile(broken, []byte("RIFF....WAVE...."), 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := os.Open(broken)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	metadata, err = tools.Inspect(context.Background(), legacy, "audio")
	if err != nil || metadata.Width != nil || metadata.Height != nil || metadata.Duration != nil {
		t.Fatal("unreadable legacy metadata did not remain nullable", metadata, err)
	}
	if _, err := (Tools{}).Inspect(context.Background(), file, "image"); err == nil {
		t.Fatal("missing media executable silently treated as corrupt metadata")
	}
}
func TestMediaOperationsShareCapacityAndCancellationWhileWaiting(t *testing.T) {
	nativeSlots <- struct{}{}
	nativeSlots <- struct{}{}
	defer func() { <-nativeSlots; <-nativeSlots }()
	started := time.Now()
	_, err := runNative(context.Background(), process.Options{Executable: "/synthetic-never-run", Timeout: 20 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > time.Second {
		t.Fatal("waiting native process ignored capacity/deadline", err)
	}
}
