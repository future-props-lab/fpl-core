package filebrowser

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"testing"
)

func TestFileMutationValidatesExactRevisionNamesAndAbsentParent(t *testing.T) {
	for _, raw := range []string{`{"name":null,"expected_revision":1}`, `{"name":"../name","expected_revision":1}`, `{"name":"ok","expected_revision":true}`, `{"name":"ok","expected_revision":1.5}`, `{"name":"ok","expected_revision":0}`, `{"expected_revision":1,"folder_id":null}`, `{"expected_revision":1,"unknown":1}`} {
		if _, err := ParseChange(protocol.LibraryMutation{Entity: "folders", Action: "patch", ID: "id", Input: json.RawMessage(raw)}); err == nil {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{`{"expected_revision":1}`, `{"expected_revision":1.0,"parent_id":null}`, `{"expected_revision":1e0,"name":"中文名称"}`} {
		change, err := ParseChange(protocol.LibraryMutation{Entity: "folders", Action: "patch", ID: "id", Input: json.RawMessage(raw)})
		if err != nil {
			t.Fatal(raw, err)
		}
		if raw == `{"expected_revision":1}` && change.ParentSet {
			t.Fatal("absent parent became root move")
		}
	}
}
