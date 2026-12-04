package filebrowser

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
)

const importTestID = "00112233-4455-4677-8899-aabbccddeeff"

func sourceMember(p string, b []byte) ImportMember {
	return ImportMember{Path: p, Size: int64(len(b)), Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }}
}
func TestImportMatchesOriginalPythonFingerprintAndUUID5(t *testing.T) {
	b, err := DirectoryImport(context.Background(), importTestID, nil, []ImportMember{sourceMember("目录/一.txt", []byte("one")), sourceMember("目录/子/二.bin", []byte{0, 1, 't', 'w', 'o'})})
	if err != nil || b.Fingerprint != "5222a52cbc25d384c8aee94c657f7edd568d03b088f0ccdd506d1a3e85801c41" {
		t.Fatal(b.Fingerprint, err)
	}
	if ImportID(importTestID, "file", "目录/一.txt") != "76a82d1a-a67d-54ca-9c5f-ae96a5cbd9f6" || ImportID(importTestID, "folder", "目录") != "e13074fe-e10d-5c00-937b-2c09ed1b5fd1" {
		t.Fatal("original identities changed")
	}
}
func TestImportRejectsUnsafeAmbiguousAndOversizedPlans(t *testing.T) {
	for _, paths := range [][]string{{"../escape"}, {"/root"}, {"C:/root"}, {"a\\b"}, {"a//b"}, {"a/../b"}, {"a", "a/b"}, {"Straße.txt", "STRASSE.txt"}, {strings.Repeat("a/", 32) + "b"}} {
		members := []ImportMember{}
		for _, p := range paths {
			members = append(members, sourceMember(p, []byte("x")))
		}
		if _, err := DirectoryImport(context.Background(), importTestID, nil, members); err == nil {
			t.Fatal("accepted", paths)
		}
	}
	m := sourceMember("large", nil)
	m.Size = ImportMaxBytes + 1
	m.Open = func() (io.ReadCloser, error) { t.Fatal("oversized plan read"); return nil, nil }
	if _, err := DirectoryImport(context.Background(), importTestID, nil, []ImportMember{m}); err == nil {
		t.Fatal("capacity accepted")
	}
}
func TestArchiveValidatesCRCLinksDuplicatesAndFileFolderConflictsBeforeWrites(t *testing.T) {
	for _, kind := range []string{"valid", "symlink", "duplicate", "collision", "traversal", "encrypted", "corrupt"} {
		t.Run(kind, func(t *testing.T) {
			var data bytes.Buffer
			z := zip.NewWriter(&data)
			name := "中文/原件.txt"
			if kind == "traversal" {
				name = "../outside"
			}
			h := &zip.FileHeader{Name: name, Method: zip.Store}
			if kind == "symlink" {
				h.SetMode(os.ModeSymlink | 0600)
			}
			if kind == "encrypted" {
				h.Flags = 1
			}
			w, err := z.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte("unique-import-payload"))
			if kind == "duplicate" {
				w, _ = z.Create(name)
				w.Write([]byte("duplicate"))
			}
			if kind == "collision" {
				w, _ = z.Create("中文")
				w.Write([]byte("file"))
			}
			z.Close()
			raw := data.Bytes()
			if kind == "corrupt" {
				at := bytes.Index(raw, []byte("unique-import-payload"))
				raw[at] = 'X'
			}
			b, err := ArchiveImport(context.Background(), importTestID, nil, bytes.NewReader(raw), int64(len(raw)))
			if kind == "valid" {
				if err != nil || len(b.Members) != 1 {
					t.Fatal(b, err)
				}
			} else if err == nil {
				t.Fatal("invalid archive accepted")
			}
		})
	}
}
