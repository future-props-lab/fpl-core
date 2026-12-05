package zipguard

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

var testLimits = Limits{Entries: 10, ArchiveBytes: 4096, ExpandedBytes: 1024}

func zipped(t *testing.T, headers ...*zip.FileHeader) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for _, header := range headers {
		output, err := archive.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if header.FileInfo().IsDir() {
			continue
		}
		if _, err := output.Write([]byte("Synthetic original")); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
func TestInventoryRejectsTraversalDuplicatesEncryptionSpecialFilesAndCapacity(t *testing.T) {
	for _, name := range []string{"../outside", "assets/../../outside", "/absolute", `assets\outside`, "C:/outside", "./C:/outside", "null\x00name", ".", "./", ""} {
		t.Run(name, func(t *testing.T) {
			raw := zipped(t, &zip.FileHeader{Name: name})
			if _, err := Open(bytes.NewReader(raw), int64(len(raw)), testLimits); err == nil {
				t.Fatal("unsafe member accepted")
			}
		})
	}
	for _, mode := range []os.FileMode{os.ModeSymlink, os.ModeNamedPipe, os.ModeSocket, os.ModeDevice} {
		header := &zip.FileHeader{Name: "special"}
		header.SetMode(mode | 0600)
		raw := zipped(t, header)
		if _, err := Open(bytes.NewReader(raw), int64(len(raw)), testLimits); err == nil {
			t.Fatal("special file accepted", mode)
		}
	}
	raw := zipped(t, &zip.FileHeader{Name: "same"}, &zip.FileHeader{Name: "same"})
	if _, err := Open(bytes.NewReader(raw), int64(len(raw)), testLimits); err == nil {
		t.Fatal("duplicate accepted")
	}
	raw = zipped(t, &zip.FileHeader{Name: "one"}, &zip.FileHeader{Name: "two"})
	for _, limits := range []Limits{{Entries: 1, ArchiveBytes: 4096, ExpandedBytes: 1024}, {Entries: 10, ArchiveBytes: 16, ExpandedBytes: 1024}, {Entries: 10, ArchiveBytes: 4096, ExpandedBytes: 20}} {
		_, err := Open(bytes.NewReader(raw), int64(len(raw)), limits)
		var public *fault.Error
		if !errors.As(err, &public) || public.Status != 413 {
			t.Fatal("limit not enforced", err)
		}
	}
	// Set the encryption bit in the central-directory header. No body is read.
	raw = zipped(t, &zip.FileHeader{Name: "encrypted"})
	central := bytes.Index(raw, []byte{'P', 'K', 1, 2})
	raw[central+8] |= 1
	if _, err := Open(bytes.NewReader(raw), int64(len(raw)), testLimits); err == nil {
		t.Fatal("encrypted member accepted")
	}
}

type failedWriter struct{ err error }

func (w failedWriter) Write([]byte) (int, error) { return 0, w.err }
func TestCopyChecksCRCAndActualBytesAndPreservesCancellationAndDestinationFailure(t *testing.T) {
	for _, method := range []uint16{zip.Store, zip.Deflate} {
		raw := zipped(t, &zip.FileHeader{Name: "assets/original", Method: method})
		files, err := Open(bytes.NewReader(raw), int64(len(raw)), testLimits)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := Copy(context.Background(), files["assets/original"], &output, 1024); err != nil || output.String() != "Synthetic original" {
			t.Fatal("original changed", err)
		}
		if err := Copy(context.Background(), files["assets/original"], io.Discard, 1); err == nil {
			t.Fatal("member limit ignored")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := Copy(ctx, files["assets/original"], io.Discard, 1024); !errors.Is(err, context.Canceled) {
			t.Fatal("cancel not propagated", err)
		}
		failure := errors.New("destination full")
		if err := Copy(context.Background(), files["assets/original"], failedWriter{failure}, 1024); !errors.Is(err, failure) {
			t.Fatal("destination error hidden", err)
		}
		if method == zip.Store {
			index := bytes.Index(raw, []byte("Synthetic original"))
			raw[index] = 'X'
			files, err = Open(bytes.NewReader(raw), int64(len(raw)), testLimits)
			if err != nil {
				t.Fatal(err)
			}
			if err := Copy(context.Background(), files["assets/original"], io.Discard, 1024); err == nil {
				t.Fatal("CRC mismatch accepted")
			}
		}
	}
	if err := Copy(context.Background(), nil, io.Discard, 1); err == nil {
		t.Fatal("missing member accepted")
	}
}
