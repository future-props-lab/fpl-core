package apphost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func establishedEmbeddedEditor(t *testing.T) (string, Definition, []byte, []byte) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	d := Definition{ApplicationID: "dsh-synthetic", Editors: true}
	owner := serviceOwner{Schema: 1, Application: d.ApplicationID, Runtime: "go", Instance: "retained-instance", Editors: true, Embedded: true}
	if err := privatefile.JSON(filepath.Join(root, "go-owner.json"), owner); err != nil {
		t.Fatal(err)
	}
	if err := initializeEditors(root); err != nil {
		t.Fatal(err)
	}
	plan := embeddedSwitch{Version: 1, State: "committed", Application: owner.Application, Instance: owner.Instance, Old: map[string][]byte{}, Next: map[string][]byte{}}
	for _, name := range []string{"go-owner.json", "identity.json", "go-installation.json", "desktop-entry.json", sourcePublicationName} {
		if name != "go-owner.json" {
			if err := privatefile.JSON(filepath.Join(root, name), map[string]string{"retained": name}); err != nil {
				t.Fatal(err)
			}
		}
		raw, _ := os.ReadFile(filepath.Join(root, name))
		plan.Old[name], plan.Next[name] = raw, raw
	}
	if err := privatefile.JSON(filepath.Join(root, embeddedSwitchFile), plan); err != nil {
		t.Fatal(err)
	}
	planRaw, _ := os.ReadFile(filepath.Join(root, embeddedSwitchFile))
	if err := privatefile.JSON(filepath.Join(root, "go-editor-upgrade.json"), editorUpgrade{1, owner.Application, owner.Instance, "complete"}); err != nil {
		t.Fatal(err)
	}
	return root, d, plan.Next["go-owner.json"], planRaw
}

func TestRepeatedEditorUpgradePreservesCommittedOwnerAndRepairsOnlyKnownMapEncoding(t *testing.T) {
	root, d, original, plan := establishedEmbeddedEditor(t)
	ctx := context.Background()
	if err := d.upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "go-owner.json"))
	if string(raw) != string(original) {
		t.Fatal("repeated upgrade changed committed bytes")
	}
	var fields map[string]json.RawMessage
	json.Unmarshal(original, &fields)
	privatefile.JSON(filepath.Join(root, "go-owner.json"), fields)
	if err := checkEmbeddedSwitch(root); err == nil {
		t.Fatal("startup accepted re-encoded metadata")
	}
	if err := d.upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(root, "go-owner.json"))
	nowPlan, _ := os.ReadFile(filepath.Join(root, embeddedSwitchFile))
	if string(raw) != string(original) || string(nowPlan) != string(plan) {
		t.Fatal("repair changed original handover evidence")
	}
	if err := checkEmbeddedSwitch(root); err != nil {
		t.Fatal(err)
	}
}

func TestEditorOwnerRepairRejectsMissingIntentChangedIdentityAndOtherMetadata(t *testing.T) {
	for _, scenario := range []string{"missing-intent", "foreign-intent", "changed-owner", "extra-field", "changed-identity", "different-encoding"} {
		t.Run(scenario, func(t *testing.T) {
			root, d, original, _ := establishedEmbeddedEditor(t)
			var fields map[string]json.RawMessage
			json.Unmarshal(original, &fields)
			if scenario == "changed-owner" {
				fields["instance"] = json.RawMessage(`"other-instance"`)
			}
			if scenario == "extra-field" {
				fields["unknown"] = json.RawMessage("true")
			}
			privatefile.JSON(filepath.Join(root, "go-owner.json"), fields)
			switch scenario {
			case "missing-intent":
				os.Remove(filepath.Join(root, "go-editor-upgrade.json"))
			case "foreign-intent":
				privatefile.JSON(filepath.Join(root, "go-editor-upgrade.json"), editorUpgrade{1, d.ApplicationID, "other-instance", "complete"})
			case "changed-identity":
				privatefile.JSON(filepath.Join(root, "identity.json"), map[string]string{"retained": "changed"})
			case "different-encoding":
				raw, _ := os.ReadFile(filepath.Join(root, "go-owner.json"))
				privatefile.Write(filepath.Join(root, "go-owner.json"), append(raw, '\n'))
			}
			before, _ := os.ReadFile(filepath.Join(root, "go-owner.json"))
			if err := d.upgrade(context.Background(), root); err == nil {
				t.Fatal("unproven owner repair accepted")
			}
			after, _ := os.ReadFile(filepath.Join(root, "go-owner.json"))
			if string(before) != string(after) {
				t.Fatal("rejected repair wrote metadata")
			}
		})
	}
}
