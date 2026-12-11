package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func TestExplicitForcedStopRestoresNewBootWithoutChangingTaskJournals(t *testing.T) {
	b, root := editorFixture(t)
	ctx := context.Background()
	b.session(ctx, "owner", editorInput{ID: "old-unconfirmed-window"})
	b.command(ctx, "begin", "old-stop")
	if err := os.WriteFile(filepath.Join(root, "unknown-task-ledger.json"), []byte(`{"remote_result":"unconfirmed","request":"original"}`), 0600); err != nil {
		t.Fatal(err)
	}
	actions := []string{}
	b.coordinate = func(_ context.Context, action, _ string) (protocol.LifecycleReceipt, error) {
		actions = append(actions, action)
		return protocol.LifecycleReceipt{}, nil
	}
	id := daemon.Identity{Service: "dsh-fixture", Instance: "fixture"}
	sum := sha256.Sum256([]byte(root))
	proof := daemon.ForcedStop{Schema: 1, ID: "11111111-1111-4111-8111-111111111111", State: "pending", Previous: daemon.State{Schema: 1, Service: id.Service, Runtime: "go", Instance: id.Instance, RootSHA256: hex.EncodeToString(sum[:]), Boot: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", PID: 42, Origin: "http://127.0.0.1:19300", Running: true}}
	if err := privatefile.JSON(filepath.Join(root, "go-force-stop.json"), proof); err != nil {
		t.Fatal(err)
	}
	if err := b.recoverForcedStop(ctx, root, id); err != nil {
		t.Fatal(err)
	}
	if !b.Ready() || len(b.state.Sessions) != 0 || b.state.LastDiscard == nil || b.state.LastDiscard.Sessions != 1 {
		t.Fatal("forced boot retained the dead window", b.state)
	}
	if len(actions) != 1 || actions[0] != "resume" {
		t.Fatal("recovery performed a task stop or submission", actions)
	}
	raw, err := os.ReadFile(filepath.Join(root, "unknown-task-ledger.json"))
	if err != nil || string(raw) != `{"remote_result":"unconfirmed","request":"original"}` {
		t.Fatal("task journal changed", string(raw), err)
	}
	if pending, err := daemon.PendingForcedStop(root, id); err != nil || pending != nil {
		t.Fatal("force intent not consumed", pending, err)
	}
	count := len(actions)
	if err := b.recoverForcedStop(ctx, root, id); err != nil || len(actions) != count {
		t.Fatal("force recovery replayed", err)
	}
}
