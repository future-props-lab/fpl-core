package mediatools

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeAudioProbeAndDeterministicClip(t *testing.T) {
	tools := Discover()
	if tools.FFmpeg == "" || tools.FFprobe == "" {
		t.Skip("native media tool fixture unavailable")
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	// A synthetic one-second 16 kHz mono PCM WAV, with no private media.
	data := make([]byte, 44+32000)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 16000)
	binary.LittleEndian.PutUint32(data[28:], 32000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], 32000)
	path := filepath.Join(root, "synthetic.wav")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	length, err := tools.Duration(context.Background(), file)
	if err != nil || length != 1000 {
		t.Fatal("native audio duration", length, err)
	}
	file.Seek(0, 0)
	metadata, err := tools.Inspect(context.Background(), file, "audio")
	if err != nil || metadata.Duration == nil || *metadata.Duration != 1000 || metadata.Width != nil || metadata.Height != nil {
		t.Fatal("native owned audio inspection", metadata, err)
	}
	file.Seek(0, 0)
	clip, cleanup, err := tools.Clip(context.Background(), file, root, 200, 700)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	defer clip.Close()
	clipped, err := tools.Duration(context.Background(), clip)
	if err != nil || clipped != 500 {
		t.Fatal("native clip timestamp/sample agreement", clipped, err)
	}
}
