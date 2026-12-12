package projectarchive

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stageRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestOpenFileFingerprintAndStageAssetKeepTheOriginalDescription(t *testing.T) {
	ctx := t.Context()
	root := stageRoot(t)
	raw, manifest := nativeExport(t)
	file, err := Stage(ctx, root, func(dst io.Writer) error {
		_, err := dst.Write(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer Discard(file)
	if _, err := file.Seek(17, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	a, digest, err := OpenFile(ctx, file, "galgame-workshop")
	if err != nil || digest != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatal("unexpected archive fingerprint", digest, err)
	}
	if offset, err := file.Seek(0, io.SeekCurrent); err != nil || offset != 17 {
		t.Fatal("archive cursor moved", offset, err)
	}
	a.Manifest.Assets[0].SHA = strings.Repeat("0", 64)
	if asset, found := a.Asset("generated"); !found || asset != manifest.Assets[0] {
		t.Fatal("changed verification metadata", asset)
	}
	if _, found := a.Asset("unknown"); found {
		t.Fatal("unknown asset")
	}
	staged, err := a.StageAsset(ctx, root, "generated")
	if err != nil {
		t.Fatal(err)
	}
	defer Discard(staged)
	info, err := staged.Stat()
	if err != nil || info.Mode().Perm() != 0600 || filepath.Dir(staged.Name()) != root {
		t.Fatal("unexpected staging location or mode", err)
	}
	if data, err := io.ReadAll(staged); err != nil || string(data) != "Generated original 中文" {
		t.Fatal("staged asset was changed or not rewound", err)
	}
	if bad, err := a.StageAsset(ctx, root, "unknown"); err == nil || bad != nil {
		t.Fatal("staged unknown asset")
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 2 {
		t.Fatal("staging failure leaked a file", err)
	}
}

func TestStageRejectsUntrustedDirectoryAndDiscardsPartialFiles(t *testing.T) {
	root := stageRoot(t)
	link := filepath.Join(stageRoot(t), "staging")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	unexpected := func(io.Writer) error {
		t.Fatal("started writing despite a failed precondition")
		return nil
	}
	if f, err := Stage(t.Context(), link, unexpected); err == nil || f != nil {
		t.Fatal("staged through a symlink")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if f, err := Stage(ctx, root, unexpected); !errors.Is(err, context.Canceled) || f != nil {
		t.Fatal("staged with a cancelled context", err)
	}
	for _, cause := range []error{io.ErrShortWrite, context.Canceled} {
		ctx, cancel := context.WithCancel(t.Context())
		f, err := Stage(ctx, root, func(w io.Writer) error {
			if _, err := io.WriteString(w, "partial"); err != nil {
				return err
			}
			if cause == context.Canceled {
				cancel()
				return nil
			}
			return cause
		})
		cancel()
		if !errors.Is(err, cause) || f != nil {
			t.Fatal("lost the original error", err)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal("staged files not cleaned up", files, err)
	}
}

func TestValidMediaKindIsAnExactMatch(t *testing.T) {
	for _, kind := range []string{"image", "video", "audio", "font", "document"} {
		if !ValidMediaKind(kind) {
			t.Fatal("rejected", kind)
		}
	}
	for _, kind := range []string{"", "mage", "image|video", " video", "Audio", "document/"} {
		if ValidMediaKind(kind) {
			t.Fatal("accepted", kind)
		}
	}
}

func TestStageExportConfirmsBeforeHandoff(t *testing.T) {
	root := stageRoot(t)
	payload := []byte(`{"id":"source"}`)
	calls := 0
	f, err := StageExport(t.Context(), root, "video-editor", payload, payload, nil, func() error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer Discard(f)
	if info, err := f.Stat(); err != nil || info.Mode().Perm() != 0600 || filepath.Dir(f.Name()) != root || calls != 1 {
		t.Fatal("invalid handoff", calls, err)
	}
	if pos, err := f.Seek(0, io.SeekCurrent); err != nil || pos != 0 {
		t.Fatal("not rewound", pos, err)
	}
	if _, _, err := OpenFile(t.Context(), f, "video-editor"); err != nil {
		t.Fatal(err)
	}
}

func TestStageExportDiscardsOnFailure(t *testing.T) {
	root := stageRoot(t)
	payload := []byte(`{"id":"source"}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stage := func(sources []Source, confirm func() error) error {
		f, err := StageExport(ctx, root, "visual-workshop", payload, payload, sources, confirm)
		if f != nil || err == nil {
			t.Fatal("unexpected handoff", f, err)
		}
		if files, e := os.ReadDir(root); e != nil || len(files) != 0 {
			t.Fatal("failed export leaked", files, e)
		}
		return err
	}
	stage(nil, nil)
	broken := Source{ID: "missing", Bytes: 1, Open: func(context.Context) (*os.File, error) { return nil, os.ErrNotExist }}
	if err := stage([]Source{broken}, func() error { t.Fatal("confirmed partial export"); return nil }); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := stage(nil, func() error { return os.ErrPermission }); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if err := stage(nil, func() error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
