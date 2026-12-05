package mediafile

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"testing"
)

func TestExactOriginalValidationMatchesOpaqueZIPAndOOXMLWithoutExtraction(t *testing.T) {
	archive := func(names ...string) []byte {
		var out bytes.Buffer
		writer := zip.NewWriter(&out)
		for _, name := range names {
			file, _ := writer.Create(name)
			file.Write([]byte("<synthetic/>"))
		}
		writer.Close()
		return out.Bytes()
	}
	for _, row := range []struct {
		name, mime string
		body       []byte
	}{
		{"opaque.zip", "application/zip", archive("../../not-extracted")},
		{"deck.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", archive("[Content_Types].xml", "_rels/.rels", "ppt/presentation.xml")},
		{"broken.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", archive("[Content_Types].xml", "_rels/.rels")},
		{"broken.zip", "application/zip", []byte("PK\x03\x04bad")},
	} {
		t.Run(row.name, func(t *testing.T) {
			want, _, expected := Validate(row.name, row.mime, row.body, 1<<20)
			got, err := ValidateOriginalReader(context.Background(), row.name, row.mime, bytes.NewReader(row.body), int64(len(row.body)), 1<<20)
			if (err == nil) != (expected == nil) || err == nil && got != want {
				t.Fatal("opaque original contract changed", err, expected)
			}
		})
	}
}

func TestExactOriginalValidationDoesNotSilentlyNormalizeSVGOrAcceptExternalGLB(t *testing.T) {
	raw := []byte(`<svg width="8" height="9"><path d="M0 0h8" fill="red"/></svg>`)
	info, normalized, err := Validate("generated.svg", "image/svg+xml", raw, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(raw, normalized) {
		t.Fatal("normalization fixture did not change")
	}
	if _, err := ValidateOriginalReader(context.Background(), "generated.svg", "image/svg+xml", bytes.NewReader(raw), int64(len(raw)), 1<<20); err == nil {
		t.Fatal("signed original silently changed")
	}
	if got, err := ValidateOriginalReader(context.Background(), "generated.svg", "image/svg+xml", bytes.NewReader(normalized), int64(len(normalized)), 1<<20); err != nil || got != info {
		t.Fatal("already normalized SVG rejected", err)
	}
	for _, json := range []string{`{"asset":{"version":"2.0"}}`, `{"asset":{"version":"2.0"},"buffers":[{"uri":"https://example.test","byteLength":3}]}`} {
		for len(json)%4 != 0 {
			json += " "
		}
		body := make([]byte, 20+len(json))
		copy(body, "glTF")
		binary.LittleEndian.PutUint32(body[4:], 2)
		binary.LittleEndian.PutUint32(body[8:], uint32(len(body)))
		binary.LittleEndian.PutUint32(body[12:], uint32(len(json)))
		copy(body[16:], "JSON")
		copy(body[20:], json)
		_, _, expected := Validate("generated.glb", "model/gltf-binary", body, 1<<20)
		_, err := ValidateOriginalReader(context.Background(), "generated.glb", "model/gltf-binary", bytes.NewReader(body), int64(len(body)), 1<<20)
		if (err == nil) != (expected == nil) {
			t.Fatal("GLB contract changed", err, expected)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ValidateOriginalReader(ctx, "generated.svg", "image/svg+xml", bytes.NewReader(normalized), int64(len(normalized)), 1<<20); err != context.Canceled {
		t.Fatal("cancellation ignored", err)
	}
}
