package sourcebusiness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestVerifiesCompleteEvidenceWithoutRequiringPrivateMetadataParent(t *testing.T) {
	_, q := readFixture(t)
	os.Chmod(filepath.Dir(q.Manifest.Path), 0755)
	m, e := ReadManifest(context.Background(), q.Manifest)
	if e != nil || len(m.Files) != 1 || m.Files["source.db"].SHA256 != q.Database.SHA256 {
		t.Fatal(e)
	}
	wrong := q.Manifest
	wrong.SHA256 = strings.Repeat("a", 64)
	if _, e := ReadManifest(context.Background(), wrong); e == nil {
		t.Fatal("wrong manifest digest accepted")
	}
	raw := []byte(`{"files":{},"files":{},"symlinks":{}}`)
	os.WriteFile(q.Manifest.Path, raw, 0600)
	if _, e := ReadManifest(context.Background(), evidence(t, q.Manifest.Path)); e == nil {
		t.Fatal("duplicate fields accepted")
	}
}
