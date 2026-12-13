package workshop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourceassets"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestOpenLibraryChecksApplicationAndLeavesNativeOnlyStoreAlone(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	db, err := sqlite.Create(ctx, filepath.Join(root, "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := sqlite.Apply(ctx, db, "assets", assets.Migrations()); err != nil {
		t.Fatal(err)
	}
	core, err := client.New("http://127.0.0.1:19310", "dsh-video-editor", strings.Repeat("x", 48))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.CloseIdleConnections)
	runtime := apphost.Runtime{Root: root, Core: core}
	bindings := sourceassets.SourceOriginalBindings{DB: db, Application: core.ApplicationID(), Service: "video"}
	other := bindings
	other.Application = "dsh-visual-workshop"
	if files, err := OpenLibrary(ctx, runtime, other); err == nil || files != nil {
		t.Fatal("accepted a different application's bindings")
	}
	files, err := OpenLibrary(ctx, runtime, bindings)
	if err != nil {
		t.Fatal(err)
	}
	imported, err := files.HasImportedOriginals(ctx)
	if err != nil || imported {
		t.Fatal(imported, err)
	}
	if _, err = os.Lstat(filepath.Join(root, "source-original-cache")); !os.IsNotExist(err) {
		t.Fatal("created a cache", err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = files.HasImportedOriginals(ctx); err == nil {
		t.Fatal("treated unavailable metadata as a native-only store")
	}
}
