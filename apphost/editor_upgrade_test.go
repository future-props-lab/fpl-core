package apphost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func TestExplicitEditorUpgradeNeverReplacesEstablishedLeasesOrSecrets(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	d := Definition{ApplicationID: "dsh-synthetic", Editors: true}
	owner := serviceOwner{Schema: 1, Application: d.ApplicationID, Runtime: "go", Instance: "synthetic-instance"}
	if err := privatefile.JSON(filepath.Join(root, "go-owner.json"), owner); err != nil {
		t.Fatal(err)
	}
	if err := privatefile.JSON(filepath.Join(root, "business.json"), map[string]string{"content": "must remain"}); err != nil {
		t.Fatal(err)
	}
	if err := d.upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	b, err := openEditors(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.session(context.Background(), "account", editorInput{ID: "retained-editor-window"}); err != nil {
		t.Fatal(err)
	}
	before, err := privatefile.Read(filepath.Join(root, "hub-control.json"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	after, _ := privatefile.Read(filepath.Join(root, "hub-control.json"), 4096)
	if string(before) != string(after) {
		t.Fatal("original control credential replaced")
	}
	b, err = openEditors(root, nil)
	if err != nil || len(b.state.Sessions) != 1 {
		t.Fatal("upgrade lost lease", err)
	}
	if err = os.Remove(filepath.Join(root, "hub-lifecycle.json")); err != nil {
		t.Fatal(err)
	}
	if err = d.upgrade(ctx, root); err == nil {
		t.Fatal("missing established leases replaced by empty state")
	}
	if _, err = os.Stat(filepath.Join(root, "hub-lifecycle.json")); !os.IsNotExist(err) {
		t.Fatal("missing lifecycle manufactured")
	}
	data, _ := privatefile.Read(filepath.Join(root, "business.json"), 4096)
	if !strings.Contains(string(data), "must remain") {
		t.Fatal("business data changed")
	}
}
func TestInterruptedFirstEditorUpgradeUsesOnlyItsOwnedIntent(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	d := Definition{ApplicationID: "dsh-synthetic", Editors: true}
	owner := serviceOwner{Schema: 1, Application: d.ApplicationID, Runtime: "go", Instance: "instance"}
	privatefile.JSON(filepath.Join(root, "go-owner.json"), owner)
	secret := strings.Repeat("original-synthetic-secret", 3)
	privatefile.JSON(filepath.Join(root, "hub-control.json"), map[string]string{"token": secret})
	if err := d.upgrade(ctx, root); err == nil {
		t.Fatal("partial control accepted without explicit intent")
	}
	privatefile.JSON(filepath.Join(root, "go-editor-upgrade.json"), editorUpgrade{1, d.ApplicationID, owner.Instance, "preparing"})
	if err := d.upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	data, _ := privatefile.Read(filepath.Join(root, "hub-control.json"), 4096)
	var control struct {
		Token string `json:"token"`
	}
	json.Unmarshal(data, &control)
	if control.Token != secret {
		t.Fatal("interrupted upgrade replaced secret")
	}
}
