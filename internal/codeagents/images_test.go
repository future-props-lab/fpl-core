package codeagents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/assistant"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func syntheticImage(t *testing.T) []byte {
	t.Helper()
	frame := image.NewNRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 32 {
			frame.SetNRGBA(x, y, color.NRGBA{R: 12, G: 34, B: 56, A: 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, frame); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func imageError(t *testing.T, err error, code string) {
	t.Helper()
	var public *fault.Error
	if !errors.As(err, &public) || public.Code != code {
		t.Fatal("image boundary error", err, code)
	}
}

func TestRealImageDecoderKeepsGeneratedOriginalAndSmallPreviewExact(t *testing.T) {
	p := agentEngine(t)
	data := syntheticImage(t)
	sum := sha256.Sum256(data)
	meta, err := p.InspectGeneratedImage(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil || meta.Width != 32 || meta.Height != 16 || meta.MIME != "image/png" || meta.Bytes != int64(len(data)) || meta.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal(meta, err)
	}
	part, err := p.PreviewImage(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	preview, err := base64.StdEncoding.DecodeString(part.Data)
	if err != nil || part.Type != "image" || part.MIME != "image/png" || !bytes.Equal(preview, data) {
		t.Fatal("small original was changed", len(preview), err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := assistant.Create(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	records, err := store.Records("synthetic-owner", "synthetic-owner")
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := records.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	owned, _, err := records.AdmitOwnedRun(context.Background(), conversation.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), "image-test-boot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owned.SaveGeneratedImage(context.Background(), "synthetic-image", bytes.NewReader(data), int64(len(data)), p); err != nil {
		t.Fatal("real decoder/original publication", err)
	}
	files, err := records.FileList(context.Background(), conversation.ID)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	file, _, err := records.OpenFile(context.Background(), conversation.ID, "outputs", files[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(file)
	file.Close()
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatal("Go original differs from processed bytes", err)
	}
	tool, err := records.ReadToolFile(context.Background(), conversation.ID, "outputs", files[0].Name, p)
	if err != nil || !strings.Contains(string(tool), "mimeType") {
		t.Fatal("real image tool preview", err)
	}
	if _, err = owned.Finish(context.Background(), "completed", nil); err != nil {
		t.Fatal(err)
	}
	detail, err := records.Detail(context.Background(), conversation.ID)
	if err != nil || len(detail.Messages) != 1 || !strings.Contains(string(detail.Messages[0].References), files[0].Name) {
		t.Fatal("real image reference lost", err)
	}
}

func TestRealImagePreviewConvertsTransparentGIFOverWhite(t *testing.T) {
	p := agentEngine(t)
	frame := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Transparent, color.RGBA{255, 0, 0, 255}})
	var source bytes.Buffer
	if err := gif.Encode(&source, frame, nil); err != nil {
		t.Fatal(err)
	}
	part, err := p.PreviewImage(context.Background(), bytes.NewReader(source.Bytes()), int64(source.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if part.MIME != "image/jpeg" {
		t.Fatal("original conversion policy changed", part.MIME)
	}
	raw, err := base64.StdEncoding.DecodeString(part.Data)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := decoded.At(0, 0).RGBA()
	if r < 65000 || g < 65000 || b < 65000 {
		t.Fatal("transparent image background changed", r, g, b)
	}
	_, err = p.InspectGeneratedImage(context.Background(), bytes.NewReader(source.Bytes()), int64(source.Len()))
	imageError(t, err, "invalid_generated_image")
}

func TestRealImageDecoderRejectsTruncationOversizedPixelsAndLengthMismatch(t *testing.T) {
	p := agentEngine(t)
	data := syntheticImage(t)
	bad := []byte("synthetic private input, never an image")
	huge := append([]byte(nil), data...)
	binary.BigEndian.PutUint32(huge[16:20], 50000)
	binary.BigEndian.PutUint32(huge[20:24], 50000)
	binary.BigEndian.PutUint32(huge[29:33], crc32.ChecksumIEEE(huge[12:29]))
	for _, row := range []struct {
		data    []byte
		claimed int64
	}{
		{data[:len(data)/2], int64(len(data) / 2)},
		{huge, int64(len(huge))},
		{data, int64(len(data)) + 1},
		{data, int64(len(data)) - 1},
		{bad, int64(len(bad))},
	} {
		_, err := p.InspectGeneratedImage(context.Background(), bytes.NewReader(row.data), row.claimed)
		imageError(t, err, "invalid_generated_image")
		if strings.Contains(err.Error(), "private input") {
			t.Fatal("decoder echoed private bytes")
		}
	}
	_, err := p.InspectGeneratedImage(context.Background(), bytes.NewReader(nil), (50<<20)+1)
	imageError(t, err, "invalid_generated_image")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = p.InspectGeneratedImage(ctx, bytes.NewReader(data), int64(len(data))); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled image operation continued", err)
	}
}
