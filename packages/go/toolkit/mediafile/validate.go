// Package mediafile validates bounded file contents without extraction, execution or remote reads.
package mediafile

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"mime"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

//go:embed formats.json
var formatsJSON []byte

type format struct {
	Kind  string   `json:"kind"`
	MIMEs []string `json:"mime_types"`
}

var formats = func() map[string]format {
	var v map[string]format
	if err := json.Unmarshal(formatsJSON, &v); err != nil {
		panic(err)
	}
	return v
}()

type Info struct {
	Filename, Extension, Kind, MIME string
	Bytes                           int64
}

// Validate returns the canonical stored bytes (SVG is normalized) and metadata.
// The caller supplies its own application/account limit in addition to format-specific bounds.
func Validate(filename, declared string, data []byte, maxBytes int64) (Info, []byte, error) {
	info, err := headerInfo(filename, declared, data[:min(len(data), 512)], int64(len(data)), maxBytes)
	if err != nil {
		return Info{}, nil, err
	}
	extension := info.Extension
	bad := func() (Info, []byte, error) {
		return Info{}, nil, fault.New(422, "invalid_file_content", "文件内容或内部结构无效")
	}
	switch extension {
	case ".txt", ".md", ".csv":
		if !utf8.Valid(data) || bytes.ContainsRune(data, 0) {
			return bad()
		}
	case ".json":
		if !utf8.Valid(data) || !json.Valid(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})) {
			return bad()
		}
	case ".zip", ".docx", ".xlsx", ".pptx":
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return bad()
		}
		if extension != ".zip" {
			required := map[string]string{".docx": "word/document.xml", ".xlsx": "xl/workbook.xml", ".pptx": "ppt/presentation.xml"}
			found := map[string]*zip.File{}
			for _, f := range archive.File {
				found[f.Name] = f
			}
			for _, name := range []string{"[Content_Types].xml", "_rels/.rels", required[extension]} {
				item := found[name]
				if item == nil || item.UncompressedSize64 == 0 || item.Flags&1 != 0 {
					return bad()
				}
			}
		}
	case ".glb":
		if !validGLB(data) {
			return bad()
		}
	case ".svg":
		value, err := NormalizeSVG(string(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
		if err != nil {
			return Info{}, nil, err
		}
		data = []byte(value.SVG)
	}
	info.Bytes = int64(len(data))
	return info, data, nil
}
func headerInfo(filename, declared string, head []byte, size, maxBytes int64) (Info, error) {
	filename = filepath.Base(filename)
	extension := strings.ToLower(filepath.Ext(filename))
	if filepath.Ext(filename) == filename {
		extension = ""
	}
	f, ok := formats[extension]
	if !ok || filename == "." || strings.ContainsAny(filename, "\x00\r\n") || utf8.RuneCountInString(filename) > 255 {
		return Info{}, fault.New(422, "unsupported_file_type", "不支持此文件类型")
	}
	if size <= 0 {
		return Info{}, fault.New(422, "invalid_file_content", "文件不能为空")
	}
	if size > maxBytes || (extension == ".svg" && size > 2<<20) || (extension == ".glb" && size > 50<<20) {
		return Info{}, fault.New(413, "file_too_large", "文件超过上传大小限制")
	}
	if !signature(extension, head) {
		return Info{}, fault.New(422, "invalid_file_content", "文件内容或内部结构无效")
	}
	resolved, _, err := mime.ParseMediaType(strings.ToLower(strings.TrimSpace(declared)))
	if err != nil {
		resolved = ""
	}
	allowed := false
	for _, v := range f.MIMEs {
		if v == resolved {
			allowed = true
		}
	}
	if !allowed {
		resolved = f.MIMEs[0]
	}
	return Info{Filename: filename, Extension: extension, Kind: f.Kind, MIME: resolved, Bytes: size}, nil
}
func signature(ext string, b []byte) bool {
	starts := func(values ...string) bool {
		for _, v := range values {
			if bytes.HasPrefix(b, []byte(v)) {
				return true
			}
		}
		return false
	}
	slice := func(start, end int) []byte {
		if start > end || start < 0 || len(b) < end {
			return nil
		}
		return b[start:end]
	}
	switch ext {
	case ".svg":
		return len(bytes.TrimSpace(b)) > 0
	case ".txt", ".md", ".json", ".csv":
		return !bytes.ContainsRune(b, 0)
	case ".doc", ".xls", ".ppt":
		return starts("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")
	case ".zip", ".docx", ".xlsx", ".pptx":
		return starts("PK\x03\x04", "PK\x05\x06")
	case ".jpg", ".jpeg":
		return starts("\xff\xd8\xff")
	case ".png":
		return starts("\x89PNG\r\n\x1a\n")
	case ".webp":
		return starts("RIFF") && string(slice(8, 12)) == "WEBP"
	case ".gif":
		return starts("GIF87a", "GIF89a")
	case ".avif":
		return bytes.Contains(b[:min(len(b), 32)], []byte("ftypavif")) || bytes.Contains(b[:min(len(b), 32)], []byte("ftypavis"))
	case ".mp4", ".mov", ".m4a":
		return bytes.Contains(slice(4, min(len(b), 16)), []byte("ftyp"))
	case ".webm", ".mkv":
		return starts("\x1aE\xdf\xa3")
	case ".mp3", ".aac":
		return starts("ID3") || (len(b) > 1 && b[0] == 0xff)
	case ".wav":
		return starts("RIFF") && string(slice(8, 12)) == "WAVE"
	case ".ogg":
		return starts("OggS")
	case ".flac":
		return starts("fLaC")
	case ".ttf":
		return starts("\x00\x01\x00\x00", "true", "typ1")
	case ".otf":
		return starts("OTTO")
	case ".woff":
		return starts("wOFF")
	case ".woff2":
		return starts("wOF2")
	case ".glb":
		return starts("glTF")
	case ".pdf":
		return starts("%PDF-")
	}
	return false
}
func validGLB(b []byte) bool {
	if len(b) < 20 || len(b) > 50<<20 || string(b[:4]) != "glTF" || binary.LittleEndian.Uint32(b[4:8]) != 2 || uint64(binary.LittleEndian.Uint32(b[8:12])) != uint64(len(b)) || string(b[16:20]) != "JSON" {
		return false
	}
	length := uint64(binary.LittleEndian.Uint32(b[12:16]))
	if length == 0 || length > 4<<20 || length%4 != 0 || 20+length > uint64(len(b)) {
		return false
	}
	var v struct {
		Asset struct {
			Version string `json:"version"`
		} `json:"asset"`
		Buffers  []map[string]json.RawMessage `json:"buffers"`
		Images   []map[string]json.RawMessage `json:"images"`
		Required json.RawMessage              `json:"extensionsRequired"`
	}
	if json.Unmarshal(b[20:20+length], &v) != nil || v.Asset.Version != "2.0" || len(v.Buffers) > 1 {
		return false
	}
	if len(v.Required) > 0 && !bytes.Equal(v.Required, []byte("null")) && !bytes.Equal(v.Required, []byte("[]")) {
		return false
	}
	for _, item := range v.Buffers {
		if item == nil || item["uri"] != nil {
			return false
		}
	}
	for _, item := range v.Images {
		if item == nil || item["uri"] != nil {
			return false
		}
		var mime string
		var index int64
		if json.Unmarshal(item["mimeType"], &mime) != nil || (mime != "image/jpeg" && mime != "image/png" && mime != "image/webp") || bytes.Equal(item["bufferView"], []byte("null")) || json.Unmarshal(item["bufferView"], &index) != nil {
			return false
		}
	}
	offset := 20 + length
	if offset == uint64(len(b)) {
		return len(v.Buffers) == 0
	}
	if offset+8 > uint64(len(b)) {
		return false
	}
	binaryLength := uint64(binary.LittleEndian.Uint32(b[offset : offset+4]))
	if string(b[offset+4:offset+8]) != "BIN\x00" || binaryLength%4 != 0 || offset+8+binaryLength != uint64(len(b)) || len(v.Buffers) != 1 {
		return false
	}
	var count int64
	return json.Unmarshal(v.Buffers[0]["byteLength"], &count) == nil && count > 0 && uint64(count) <= binaryLength
}
