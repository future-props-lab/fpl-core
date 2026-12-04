package resources

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestCachedChunksRejectSameSizeMutationEvenWithRestoredModificationTime(t *testing.T) {
	l, _ := libraryFixture(t)
	ctx := context.Background()
	original := bytes.Repeat([]byte("synthetic-content-"), 65536)
	resource, err := l.Put(ctx, bytes.NewReader(original), "synthetic.bin", "application/octet-stream", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	var reconstructed []byte
	for offset := int64(0); offset < resource.ByteSize; {
		chunk, err := l.Chunk(ctx, resource.ID, offset, 16384)
		if err != nil {
			t.Fatal(err)
		}
		data, err := base64.StdEncoding.DecodeString(chunk.Data)
		if err != nil {
			t.Fatal(err)
		}
		reconstructed = append(reconstructed, data...)
		offset = chunk.NextOffset
	}
	if !bytes.Equal(reconstructed, original) {
		t.Fatal("chunk verification changed content")
	}
	path := filepath.Join(l.root, resource.SHA256)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, supported := fileRevisionOf(before); !supported {
		t.Skip("stable change-time stamps unavailable on this platform")
	}
	mutated := bytes.Clone(original)
	mutated[len(mutated)-1] ^= 1
	if err := os.WriteFile(path, mutated, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Chunk(ctx, resource.ID, 0, 16384); err == nil {
		t.Fatal("cached digest trusted restored mtime after mutation")
	}
}

func TestVerificationUsesOpenedFileVersionAndSurvivesConcurrentChunkReaders(t *testing.T) {
	l, _ := libraryFixture(t)
	ctx := context.Background()
	original := bytes.Repeat([]byte("concurrent-synthetic"), 65536)
	resource, err := l.Put(ctx, bytes.NewReader(original), "synthetic.bin", "application/octet-stream", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for n := range 12 {
		wg.Go(func() {
			offset := int64(n * 1024)
			chunk, err := l.Chunk(ctx, resource.ID, offset, 32768)
			if err != nil {
				t.Error(err)
				return
			}
			data, err := base64.StdEncoding.DecodeString(chunk.Data)
			if err != nil || !bytes.Equal(data, original[offset:offset+int64(len(data))]) {
				t.Error("concurrent chunk content changed", err)
			}
		})
	}
	wg.Wait()
	file, _, verified, err := l.verifiedContent(ctx, resource.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	path := filepath.Join(l.root, resource.SHA256)
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), len(original)), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if sameFileVersion(verified, after) {
		t.Fatal("opened verified version did not detect subsequent mutation")
	}
	if _, err := l.Chunk(ctx, resource.ID, 0, 1024); err == nil {
		t.Fatal("mutated file served after concurrent verification")
	}
}

func TestFileReplacementRevalidatesAndEmptyFinalChunkRetainsEOF(t *testing.T) {
	l, _ := libraryFixture(t)
	ctx := context.Background()
	resource, err := l.Put(ctx, bytes.NewBufferString("original"), "synthetic.txt", "text/plain", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	file, _, err := l.Content(ctx, resource.ID)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	path := filepath.Join(l.root, resource.SHA256)
	temporary, err := os.CreateTemp(l.root, "replacement-")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := temporary.WriteString("replaced"); err != nil {
		t.Fatal(err)
	}
	temporary.Close()
	if err := os.Rename(temporary.Name(), path); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Chunk(ctx, resource.ID, 0, 8); err == nil {
		t.Fatal("same-size replacement trusted cached digest")
	}
	empty, err := l.Put(ctx, bytes.NewReader(nil), "empty.txt", "text/plain", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := l.Chunk(ctx, empty.ID, 0, 1)
	if err != nil || !chunk.EOF || chunk.Offset != 0 || chunk.NextOffset != 0 || chunk.Data != "" {
		t.Fatal("empty final chunk", err)
	}
}

func BenchmarkChunkVerification(b *testing.B) {
	for _, cached := range []bool{false, true} {
		b.Run(fmt.Sprintf("cached=%t", cached), func(b *testing.B) {
			l, _ := libraryFixture(b)
			ctx := context.Background()
			data := bytes.Repeat([]byte("0123456789abcdef"), 1<<20)
			resource, err := l.Put(ctx, bytes.NewReader(data), "benchmark.bin", "application/octet-stream", "core", "")
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(resource.ByteSize)
			b.ResetTimer()
			for b.Loop() {
				for offset := int64(0); offset < resource.ByteSize; {
					if !cached {
						l.verifiedMu.Lock()
						l.verified = nil
						l.verifiedMu.Unlock()
					}
					chunk, err := l.Chunk(ctx, resource.ID, offset, 256<<10)
					if err != nil {
						b.Fatal(err)
					}
					offset = chunk.NextOffset
				}
			}
		})
	}
}
