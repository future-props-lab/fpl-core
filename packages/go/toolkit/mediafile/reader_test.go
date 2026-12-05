package mediafile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStreamingJSONAgreesWithIndependentJSONValidator(t *testing.T) {
	samples := []string{`{}`, `[]`, `0`, `-0`, `-10.5e+08`, `1e9999`, `true`, `false`, `null`, `{"a":[1,true,null,{"nested":"中文 🧭"}]}`, `"\uD800"`, `"\uDC00"`, `"\uD83E\uDDED"`, `"\"\\\/\b\f\n\r\t"`, ``, "\xff", `01`, `-01`, `+1`, `.1`, `1.`, `1e`, `1e+`, `[1,]`, `{"a":1,}`, `{1:true}`, `{"a" true}`, `{"a":}`, `[truefalse]`, `{}[]`, `true trailing`, "\"line\nfeed\"", `"\x00"`, `"\u0X00"`, `"\`, strings.Repeat("[", 10000) + "0" + strings.Repeat("]", 10000), strings.Repeat("[", 10001) + "0" + strings.Repeat("]", 10001)}
	seed := []byte(`{"a":[0,-1.25e-2,true,false,null,"text 🧭",{"b":1}]}`)
	random := rand.New(rand.NewPCG(13, 47))
	for range 800 {
		raw := append([]byte{}, seed...)
		for range 1 + random.IntN(3) {
			at := random.IntN(len(raw))
			raw[at] = byte(random.IntN(256))
		}
		samples = append(samples, string(raw))
	}
	for index, value := range samples {
		raw := []byte(value)
		expected := utf8.Valid(raw) && json.Valid(raw)
		_, err := ValidateReader(context.Background(), "synthetic.json", "application/json", bytes.NewReader(raw), int64(len(raw)), 1<<20)
		if (err == nil) != expected {
			t.Errorf("case %d independent validation differs: expected valid=%v error=%v", index, expected, err)
		}
	}
	bom := []byte("\xef\xbb\xbf{\"x\":1}")
	if _, err := ValidateReader(context.Background(), "synthetic.json", "application/json", bytes.NewReader(bom), int64(len(bom)), 100); err != nil {
		t.Fatal("UTF-8 BOM rejected", err)
	}
}
func TestStreamingMediaMetadataMatchesBoundedByteValidation(t *testing.T) {
	for _, sample := range []struct {
		name, mime string
		body       []byte
	}{
		{"picture.png", "application/octet-stream", []byte("\x89PNG\r\n\x1a\n")},
		{"audio.wav", "audio/x-wav", []byte("RIFF....WAVE....")},
		{"movie.mp4", "video/mp4", []byte("....ftypisom....")},
		{"font.woff2", "font/woff2", []byte("wOF2....")},
		{"document.pdf", "application/pdf", []byte("%PDF-1.4\n")},
		{"note.md", "text/plain", []byte("中文 🧭\n")},
		{"invalid.txt", "text/plain", []byte("valid" + strings.Repeat("a", 512) + "\x00bad")},
		{"invalid.json", "application/json", []byte(`{"valid":` + strings.Repeat(" ", 512) + `false,}`)},
	} {
		t.Run(sample.name, func(t *testing.T) {
			size := int64(len(sample.body))
			expected, _, byteErr := Validate(sample.name, sample.mime, sample.body, 1<<20)
			info, err := ValidateReader(context.Background(), sample.name, sample.mime, bytes.NewReader(sample.body), size, 1<<20)
			if (err == nil) != (byteErr == nil) || err == nil && !reflect.DeepEqual(info, expected) {
				t.Fatal("streaming contract differs", info, expected, err, byteErr)
			}
		})
	}
}

type virtualJSON struct {
	size    int64
	maxRead int
	read    int64
}

func (v *virtualJSON) ReadAt(b []byte, off int64) (int, error) {
	if len(b) > v.maxRead {
		v.maxRead = len(b)
	}
	if off >= v.size {
		return 0, io.EOF
	}
	n := min(int64(len(b)), v.size-off)
	for index := int64(0); index < n; index++ {
		at := off + index
		switch {
		case at == 0:
			b[index] = '['
		case at == v.size-1:
			b[index] = ']'
		case at%2 == 1:
			b[index] = '0'
		default:
			b[index] = ','
		}
	}
	v.read += n
	if n < int64(len(b)) {
		return int(n), io.EOF
	}
	return int(n), nil
}
func TestStreamingLargeDocumentUsesBoundedReadsAndHonorsCancellation(t *testing.T) {
	source := &virtualJSON{size: 4*1024*1024 + 1}
	info, err := ValidateReader(context.Background(), "generated.json", "application/json", source, source.size, 8<<20)
	if err != nil || info.Bytes != source.size || source.maxRead > 32<<10 || source.read < source.size {
		t.Fatal("large document was not bounded/full validated", info, source.maxRead, err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ValidateReader(canceled, "generated.json", "application/json", source, source.size, 8<<20); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
	if _, err := ValidateReader(context.Background(), "generated.json", "application/json", source, source.size, 100); err == nil {
		t.Fatal("caller size bound ignored")
	}
}
func TestStreamingValidationPreservesFDOffsetAndRejectsTransformingFormats(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "generated.txt")
	if err := os.WriteFile(path, []byte("Generated original 🧭"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	file.Seek(5, io.SeekStart)
	info, _ := file.Stat()
	if _, err := ValidateReader(context.Background(), "generated.txt", "text/plain", file, info.Size(), 100); err != nil {
		t.Fatal(err)
	}
	if offset, _ := file.Seek(0, io.SeekCurrent); offset != 5 {
		t.Fatal("source FD offset changed")
	}
	svg := []byte(`<svg width="1" height="1"/>`)
	if _, err := ValidateReader(context.Background(), "generated.svg", "image/svg+xml", bytes.NewReader(svg), int64(len(svg)), 100); err == nil {
		t.Fatal("SVG normalization silently skipped")
	}
	if _, err := ValidateReader(context.Background(), "truncated.png", "image/png", bytes.NewReader([]byte("\x89PNG\r\n\x1a\n")), 1000, 2000); err == nil {
		t.Fatal("short source accepted")
	}
}
