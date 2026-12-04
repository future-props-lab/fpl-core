package storage

import (
	"bytes"
	"io"
	"os"
	"path"
	"strings"
	"unicode/utf8"
)

const skillTextLimit int64 = 256 << 10
const skillImageLimit int64 = 8 << 20

var skillImageTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif"}

func skillImageSignature(data []byte, suffix string) bool {
	switch suffix {
	case ".png":
		return bytes.HasPrefix(data, []byte{137, 80, 78, 71, 13, 10, 26, 10})
	case ".jpg", ".jpeg":
		return bytes.HasPrefix(data, []byte{255, 216, 255})
	case ".gif":
		return bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))
	case ".webp":
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	}
	return false
}
func skillFileKind(file *os.File, name string, size int64) (string, error) {
	defer file.Seek(0, io.SeekStart)
	suffix := strings.ToLower(path.Ext(name))
	if skillImageTypes[suffix] != "" {
		if size > skillImageLimit {
			return "other", nil
		}
		signature := make([]byte, 16)
		n, err := file.Read(signature)
		if err != nil && err != io.EOF {
			return "", err
		}
		if skillImageSignature(signature[:n], suffix) {
			return "image", nil
		}
		return "other", nil
	}
	if size > skillTextLimit {
		return "other", nil
	}
	data, err := io.ReadAll(io.LimitReader(file, skillTextLimit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > skillTextLimit || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return "other", nil
	}
	return "text", nil
}
