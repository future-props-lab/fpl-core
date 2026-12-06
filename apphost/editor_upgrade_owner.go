package apphost

import (
	"bytes"
	"encoding/json"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// Repeated editor upgrades must preserve the exact committed handover bytes.
// The old upgrader unnecessarily map-encoded an already enabled owner. Repair
// only that exact encoding, under the explicit offline upgrade's lifecycle lock.
// Normal startup continues to reject every mixed metadata set.
func preserveEstablishedEditorOwner(root string, owner serviceOwner) error {
	plan, err := readEmbeddedSwitch(root)
	if err != nil || plan == nil {
		return err
	}
	if plan.State != "committed" || plan.Application != owner.Application || plan.Instance != owner.Instance {
		return embeddedSwitchError()
	}
	for name, want := range plan.Next {
		if name == "go-owner.json" {
			continue
		}
		got, err := privatefile.Read(filepath.Join(root, name), 32<<10)
		if err != nil || !bytes.Equal(got, want) {
			return embeddedSwitchError()
		}
	}
	want := plan.Next["go-owner.json"]
	raw, err := privatefile.Read(filepath.Join(root, "go-owner.json"), 4096)
	if err != nil {
		return err
	}
	if bytes.Equal(raw, want) {
		return nil
	}
	var expected serviceOwner
	if json.Unmarshal(want, &expected) != nil || expected != owner || !expected.Editors || !expected.Embedded {
		return embeddedSwitchError()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(want, &fields) != nil {
		return embeddedSwitchError()
	}
	fields["editor_barrier"] = json.RawMessage("true")
	knownEncoding, err := json.Marshal(fields)
	if err != nil || !bytes.Equal(raw, append(knownEncoding, '\n')) {
		return embeddedSwitchError()
	}
	intentRaw, err := privatefile.Read(filepath.Join(root, "go-editor-upgrade.json"), 4096)
	var intent editorUpgrade
	if err != nil || json.Unmarshal(intentRaw, &intent) != nil || intent != (editorUpgrade{1, owner.Application, owner.Instance, "complete"}) {
		return embeddedSwitchError()
	}
	return privatefile.Write(filepath.Join(root, "go-owner.json"), want)
}
