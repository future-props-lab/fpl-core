package mediafile

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestSVGRemainsSelfContainedAndEditable(t *testing.T) {
	value, err := NormalizeSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 60"><defs><path id="p" d="M0 0h5"/></defs><g style="fill: currentColor; color: rebeccapurple"><use href="#p"/><rect width="20" height="30"/></g></svg>`)
	if err != nil || value.Width != 100 || value.Height != 60 || !strings.Contains(value.SVG, `href="#p"`) || !strings.Contains(value.SVG, "#663399") {
		t.Fatal(value, err)
	}
	normalized, err := NormalizeSVG(value.SVG)
	if err != nil || normalized.SVG != value.SVG {
		t.Fatal("normalization not stable", normalized, err)
	}
	mono, err := NormalizeSVG(`<svg width="8" height="9"><path d="M0 0h8" fill="hsl(120,100%,50%)"/></svg>`)
	if err != nil || !mono.Monochrome || !strings.Contains(mono.SVG, "#00ff00") {
		t.Fatal(mono, err)
	}
	for _, body := range []string{
		`<!DOCTYPE svg [<!ENTITY a "secret">]><svg width="1" height="1"><title>&a;</title></svg>`,
		`<svg width="1" height="1"><script>alert(1)</script></svg>`,
		`<svg width="1" height="1"><image href="https://example.test/image.png"/></svg>`,
		`<svg width="1" height="1"><path onclick="alert(1)"/></svg>`,
		`<svg width="1" height="1"><use href="file:///private/file"/></svg>`,
		`<svg width="1" height="1"><path fill="url(https://example.test)"/></svg>`,
		`<svg width="1" height="1"><use href="#missing"/></svg>`,
		`<svg width="1" height="1"><g id="self"><use href="#self"/></g></svg>`,
		`<svg width="1" height="1"><g id="duplicate"/><g id="duplicate"/></svg>`,
		`<svg width="1" height="1"><path style="filter:url(#x)"/></svg>`,
		`<svg width="NaN" height="1"/>`, `<svg width="10001" height="1"/>`,
		`<svg width="1" height="1"/><svg width="1" height="1"/>`,
		`<svg width="1" height="1"><path fill="rgba(1,2,3,4)"/></svg>`,
	} {
		if _, err := NormalizeSVG(body); err == nil {
			t.Fatalf("unsafe or malformed SVG accepted: %s", body)
		}
	}
}
func TestFullTextAndArchiveChecksDoNotExtract(t *testing.T) {
	for _, body := range [][]byte{[]byte("not json"), []byte(`{"x":1} trailing`), []byte("\xff"), []byte("{\"x\":\x00}")} {
		if _, _, err := Validate("data.json", "application/json", body, 1000); err == nil {
			t.Fatal("invalid JSON accepted")
		}
	}
	info, data, err := Validate("note.txt", "application/unknown", []byte("中文 text"), 1000)
	if err != nil || info.MIME != "text/plain" || string(data) != "中文 text" {
		t.Fatal(info, err)
	}
	if _, _, err := Validate("note.txt", "text/plain", []byte("valid\x00bad"), 1000); err == nil {
		t.Fatal("NUL text accepted")
	}
	archive := func(names ...string) []byte {
		var out bytes.Buffer
		writer := zip.NewWriter(&out)
		for _, name := range names {
			part, _ := writer.Create(name)
			part.Write([]byte("<synthetic/>"))
		}
		writer.Close()
		return out.Bytes()
	}
	if _, _, err := Validate("deck.pptx", "application/octet-stream", archive("[Content_Types].xml", "_rels/.rels"), 10000); err == nil {
		t.Fatal("missing presentation accepted")
	}
	if _, _, err := Validate("deck.pptx", "application/octet-stream", archive("[Content_Types].xml", "_rels/.rels", "ppt/presentation.xml"), 10000); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Validate("unsafe.zip", "application/zip", archive("../../not-extracted"), 10000); err != nil {
		t.Fatal("storage must not extract contents", err)
	}
	for _, b := range [][]byte{{0}, {1, 2}, {1, 2, 3}, {1, 2, 3, 4}} {
		if _, _, err := Validate("video.mp4", "video/mp4", b, 100); err == nil {
			t.Fatal("short header accepted")
		}
	}
}
func TestGLBRejectsExternalResourcesAndBrokenLengths(t *testing.T) {
	glb := func(json string) []byte {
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
		return body
	}
	for _, value := range []string{`{"asset":{"version":"2.0"}}`, `{"asset":{"version":"2.0"},"buffers":[]}`} {
		if _, _, err := Validate("model.glb", "model/gltf-binary", glb(value), 10000); err != nil {
			t.Fatal(err)
		}
	}
	for _, value := range []string{`{"asset":{"version":"1.0"}}`, `{"asset":{"version":"2.0"},"buffers":[{"uri":"https://example.test","byteLength":3}]}`, `{"asset":{"version":"2.0"},"images":[{"mimeType":"image/png","bufferView":null}]}`, `{"asset":{"version":"2.0"},"extensionsRequired":["unsafe"]}`} {
		if _, _, err := Validate("model.glb", "model/gltf-binary", glb(value), 10000); err == nil {
			t.Fatal("invalid GLB accepted", value)
		}
	}
	body := glb(`{"asset":{"version":"2.0"}}`)
	body[8]++
	if _, _, err := Validate("model.glb", "model/gltf-binary", body, 10000); err == nil {
		t.Fatal("broken total length accepted")
	}
}
