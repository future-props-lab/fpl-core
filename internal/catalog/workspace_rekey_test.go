package catalog

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceRekeyPreservesOpaqueMetadataAndReplacesOnlyCredentialDomains(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	old, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(root, "next")
	os.Mkdir(next, 0700)
	target, err := secrets.Initialize(next)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := old.Encrypt("synthetic-original-key")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ciphertext)
	changed, err := RekeyWorkspaceConfig("credential:test", raw, old, target)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	json.Unmarshal(changed, &got)
	if string(changed) == string(raw) || strings.Contains(string(changed), "synthetic-original-key") {
		t.Fatal("key copied or leaked")
	}
	if key, e := target.Decrypt(got); e != nil || key != "synthetic-original-key" {
		t.Fatal("new domain cannot read original key", e)
	}
	if _, e := old.Decrypt(got); e == nil {
		t.Fatal("source domain still reads target credential")
	}
	original := json.RawMessage(`{"unknown":{"large":9007199254740993},"providers":[]}`)
	for _, id := range []string{"catalog", "connections", "defaults", "settings"} {
		v, e := RekeyWorkspaceConfig(id, original, old, target)
		if e != nil || string(v) != string(original) {
			t.Fatal("opaque metadata changed", e)
		}
	}
	archive := json.RawMessage(`{"model_providers":[{"unknown":9007199254740993,"account_credential":{"encryption":"fpl-account-fernet-v1","future":1.0,"ciphertext":` + string(raw) + `}}],"future":9007199254740993}`)
	nextArchive, err := RekeyWorkspaceConfig("_go_source_catalog_retired_v1", archive, old, target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(nextArchive), "9007199254740993") || !strings.Contains(string(nextArchive), `"future":1.0`) {
		t.Fatal("retired history metadata lost")
	}
	if strings.Contains(string(nextArchive), ciphertext) || strings.Contains(string(nextArchive), "synthetic-original-key") {
		t.Fatal("retired key not rekeyed privately")
	}
	if _, err = RekeyWorkspaceConfig("credential:test", raw, old, old); err == nil {
		t.Fatal("shared key domain accepted")
	}
	if _, err = RekeyWorkspaceConfig("credential:test", json.RawMessage(`"corrupt"`), old, target); err == nil {
		t.Fatal("unreadable source silently accepted")
	}
	if _, err = RekeyWorkspaceConfig("unknown-live-controller", original, old, target); err == nil {
		t.Fatal("unselected controller imported")
	}
}
