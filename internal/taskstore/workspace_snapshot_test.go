package taskstore

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestWorkspaceSnapshotKeepsExactApplicationNamespaceAndUnconfirmedEvidence(t *testing.T) {
	s, sourceRoot := testStore(t)
	ctx := context.Background()
	config := json.RawMessage(`{"large":9007199254740993,"whole":1.0,"providers":[]}`)
	if _, err := s.SaveConfig(ctx, "catalog", config, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveConfig(ctx, "private-other-controller", json.RawMessage(`{"secret":"not-model-config"}`), 0); err != nil {
		t.Fatal(err)
	}
	input := request("owned")
	input.ApplicationID = "dsh-visual-workshop"
	input.ResourceIDs = []string{"shared-reference"}
	owned, _, err := s.Admit(ctx, input, json.RawMessage(`{"native":"opaque"}`))
	if err != nil {
		t.Fatal(err)
	}
	foreign := request("foreign")
	foreign.ApplicationID = "dsh-video-editor"
	foreignTask, _, err := s.Admit(ctx, foreign, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"agent-input:" + owned.ID + ":reply", "agent-cancel:" + owned.ID, "agent-input:" + foreignTask.ID + ":reply", "agent-cancel:" + foreignTask.ID} {
		if _, err = s.SaveConfig(ctx, key, json.RawMessage(`{"state":"issued_intent"}`), 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []protocol.Resource{{ID: "owned", ApplicationID: input.ApplicationID}, {ID: "foreign", ApplicationID: foreign.ApplicationID}, {ID: "shared-reference", ApplicationID: "core"}} {
		if _, err = s.RecordResource(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Event(ctx, owned.ID, "original", config); err != nil {
		t.Fatal(err)
	}
	path, err := s.outcomePath(owned.ID)
	if err != nil {
		t.Fatal(err)
	}
	pending := []byte(`{"state":"preserved_unknown","never_confirm":true}`)
	if err = os.WriteFile(path, pending, 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.SnapshotWorkspace(ctx, input.ApplicationID)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	reader, err := ReadWorkspaceSnapshot(ctx, sourceRoot, input.ApplicationID)
	if err != nil {
		t.Fatal("read-only native export while writer lock held", err)
	}
	if reader.Summary().SHA256 != snapshot.Summary().SHA256 {
		t.Fatal("read-only export changed namespace")
	}
	reader.Close()
	if _, err = json.Marshal(snapshot); err == nil {
		t.Fatal("private config/task snapshot serialized")
	}
	if len(snapshot.state.Configs) != 3 || snapshot.state.Configs[2].Value != string(config) || len(snapshot.state.Tasks) != 1 || snapshot.state.Tasks[0].ID != owned.ID || len(snapshot.state.Resources) != 2 || len(snapshot.state.Artifacts) != 1 || string(snapshot.state.Artifacts[0].Bytes) != string(pending) {
		t.Fatal("snapshot lost original bytes or included foreign controller state")
	}
	before, err := s.Task(ctx, owned.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before.Status != owned.Status || snapshot.Summary().PendingArtifacts != 1 {
		t.Fatal("read-only snapshot confirmed unknown outcome")
	}
	if err = s.Event(ctx, (func() string {
		v, _, e := s.Admit(ctx, foreign, json.RawMessage(`{}`))
		if e != nil {
			t.Fatal(e)
		}
		return v.ID
	})(), "foreign-update", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err = snapshot.Check(ctx); err != nil {
		t.Fatal("unrelated application invalidated snapshot", err)
	}
	if err = s.Event(ctx, owned.ID, "changed", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err = snapshot.Check(ctx); err == nil {
		t.Fatal("source task changed but transfer stayed current")
	}
	snapshot.Close()
	if err = snapshot.Check(ctx); err == nil {
		t.Fatal("closed snapshot still usable")
	}
}
