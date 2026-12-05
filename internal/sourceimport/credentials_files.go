package sourceimport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

type credentialsHeld struct {
	file    *os.File
	path    string
	version unix.Stat_t
}

func credentialsSHA(raw []byte) string { s := sha256.Sum256(raw); return hex.EncodeToString(s[:]) }
func credentialsDigest(s string) bool {
	raw, e := hex.DecodeString(s)
	return e == nil && len(raw) == 32 && hex.EncodeToString(raw) == s
}

// Each path component is opened relative to a held parent with NOFOLLOW. A
// directory swap cannot redirect the subsequent read through the held file.
func credentialsOpenPath(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, credentialsError()
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, credentialsError()
	}
	for i, part := range parts {
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
		if i < len(parts)-1 {
			flags |= unix.O_DIRECTORY
		}
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return nil, credentialsError()
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), "private-verified-source"), nil
}
func credentialsOpen(e CredentialsFileEvidence, limit int64) (*credentialsHeld, error) {
	if e.Bytes <= 0 || e.Bytes > limit || !credentialsDigest(e.SHA256) {
		return nil, credentialsError()
	}
	path, err := filepath.Abs(e.Path)
	if err != nil {
		return nil, credentialsError()
	}
	f, err := credentialsOpenPath(path)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size != e.Bytes {
		f.Close()
		return nil, credentialsError()
	}
	h := &credentialsHeld{f, path, st}
	if h.verify() != nil {
		f.Close()
		return nil, credentialsError()
	}
	return h, nil
}
func credentialsSameVersion(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
func (h *credentialsHeld) verify() error {
	var st unix.Stat_t
	if unix.Fstat(int(h.file.Fd()), &st) != nil || !credentialsSameVersion(h.version, st) {
		return credentialsError()
	}
	current, err := credentialsOpenPath(h.path)
	if err != nil {
		return err
	}
	defer current.Close()
	if unix.Fstat(int(current.Fd()), &st) != nil || !credentialsSameVersion(h.version, st) {
		return credentialsError()
	}
	return nil
}

type credentialsContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r credentialsContextReader) Read(b []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, r.ctx.Err()
	}
	return r.r.Read(b)
}
func (h *credentialsHeld) read(ctx context.Context, e CredentialsFileEvidence) ([]byte, error) {
	var buffer bytes.Buffer
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(&buffer, hash), io.LimitReader(credentialsContextReader{ctx, h.file}, e.Bytes+1))
	if ctx.Err() != nil {
		clear(buffer.Bytes())
		return nil, ctx.Err()
	}
	if err != nil || n != e.Bytes || hex.EncodeToString(hash.Sum(nil)) != e.SHA256 || h.verify() != nil {
		clear(buffer.Bytes())
		return nil, credentialsError()
	}
	return buffer.Bytes(), nil
}

type credentialsManifestEntry struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
}

func credentialsManifest(raw []byte, config CredentialsFileEvidence) error {
	if !utf8.Valid(raw) {
		return credentialsError()
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if credentialsUniqueJSON(d, 0) != nil {
		return credentialsError()
	}
	if _, err := d.Token(); err != io.EOF {
		return credentialsError()
	}
	var m struct {
		Files    map[string]json.RawMessage `json:"files"`
		Symlinks map[string]string          `json:"symlinks"`
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || m.Files == nil || m.Symlinks == nil {
		return credentialsError()
	}
	var entry credentialsManifestEntry
	entryRaw, ok := m.Files[credentialsConfigPath]
	if !ok {
		return credentialsError()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(entryRaw, &fields) != nil || len(fields) != 3 {
		return credentialsError()
	}
	for _, name := range []string{"bytes", "sha256", "mode"} {
		if len(fields[name]) == 0 || bytes.Equal(bytes.TrimSpace(fields[name]), []byte("null")) {
			return credentialsError()
		}
	}
	d = json.NewDecoder(bytes.NewReader(entryRaw))
	d.DisallowUnknownFields()
	if d.Decode(&entry) != nil || entry.Bytes != config.Bytes || entry.SHA256 != config.SHA256 || entry.Mode > 0777 || entry.Mode&0077 != 0 {
		return credentialsError()
	}
	for link := range m.Symlinks {
		if link == credentialsConfigPath || strings.HasPrefix(credentialsConfigPath, link+"/") {
			return credentialsError()
		}
	}
	return nil
}
func credentialsUniqueJSON(d *json.Decoder, depth int) error {
	if depth > 40 {
		return credentialsError()
	}
	token, err := d.Token()
	if err != nil {
		return credentialsError()
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return credentialsError()
			}
			seen[name] = true
			if err := credentialsUniqueJSON(d, depth+1); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := credentialsUniqueJSON(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return credentialsError()
	}
	_, err = d.Token()
	if err != nil {
		return credentialsError()
	}
	return nil
}
