package assistantaction

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func deliveryFixture(t *testing.T) (Scope, assistant.Records, *assistant.Store, string, string) {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := assistant.Create(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	records, _ := store.Records("owner", "owner")
	conversation, err := records.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := records.Propose(ctx, conversation.ID, json.RawMessage(`{"tool_name":"fpl_operation:presentation.create_project","arguments":{"body":{"title":"approved"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		ID  string `json:"id"`
		SHA string `json:"arguments_sha256"`
	}
	if err = json.Unmarshal(raw, &action); err != nil {
		t.Fatal(err)
	}
	approval, _ := json.Marshal(map[string]any{"approve": true, "arguments_sha256": action.SHA})
	if _, err = records.Decide(ctx, conversation.ID, action.ID, approval); err != nil {
		t.Fatal(err)
	}
	scope := Scope{AccountID: "owner", Conversation: conversation.ID, Authorize: func(context.Context) error { return nil }}
	scope.Claim = func(ctx context.Context, id string, available func(string) bool) (assistant.OwnedAction, json.RawMessage, error) {
		return records.ClaimApprovedAction(ctx, conversation.ID, id, "delivery-boot", available)
	}
	return scope, records, store, root, action.ID
}
func TestPendingActionDeliveryRetriesLocallyAndCloseClearsOnlyRecoveredErrors(t *testing.T) {
	for _, mode := range []string{"sql-only", "both-stores"} {
		t.Run(mode, func(t *testing.T) {
			scope, records, _, root, id := deliveryFixture(t)
			ctx := context.Background()
			db, err := sqlite.Open(ctx, filepath.Join(root, "amadeus.sqlite3"), false)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec(`CREATE TRIGGER hold_manager_delivery BEFORE UPDATE OF retired_at ON amadeus_go_action_ownership BEGIN SELECT RAISE(ABORT,'temporary outage'); END`); err != nil {
				t.Fatal(err)
			}
			blocked := filepath.Join(root, ".go-action-outcome-"+id+".json")
			if mode == "both-stores" {
				if err = os.Mkdir(blocked, 0700); err != nil {
					t.Fatal(err)
				}
			}
			var calls atomic.Int32
			scope.Operations = operationEffect{ready: true, run: func(context.Context, assistant.OwnedAction) (json.RawMessage, error) {
				calls.Add(1)
				return json.RawMessage(`{"confirmed":"provider committed once","id":9007199254740993,"decimal":1.0}`), nil
			}}
			manager := New()
			defer manager.Close()
			if _, err = manager.Execute(ctx, scope, id); err == nil {
				t.Fatal("failed delivery was acknowledged")
			}
			if calls.Load() != 1 || len(manager.pending) != 1 || len(manager.errors) != 0 {
				t.Fatal("actual confirmation not retained as recoverable delivery", calls.Load(), len(manager.pending), len(manager.errors))
			}
			if mode == "both-stores" {
				if err = os.Remove(blocked); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = db.Exec(`DROP TRIGGER hold_manager_delivery`); err != nil {
				t.Fatal(err)
			}
			if err = manager.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			if err = manager.Close(); err != nil {
				t.Fatal("temporary failure remained a permanent close error", err)
			}
			if calls.Load() != 1 || len(manager.pending) != 0 {
				t.Fatal("flush replayed effect or kept settled pending", calls.Load(), len(manager.pending))
			}
			detail, err := records.Detail(ctx, scope.Conversation)
			if err != nil || len(detail.Actions) != 1 || !strings.Contains(string(detail.Actions[0]), `"status":"completed"`) || !strings.Contains(string(detail.Actions[0]), `9007199254740993`) || !strings.Contains(string(detail.Actions[0]), `1.0`) {
				t.Fatal("retained confirmation lost precision", detail, err)
			}
		})
	}
}
func TestLocalDeliveryDoesNotClearRealOwnershipConflict(t *testing.T) {
	scope, _, _, root, id := deliveryFixture(t)
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(root, "amadeus.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	scope.Operations = operationEffect{ready: true, run: func(context.Context, assistant.OwnedAction) (json.RawMessage, error) {
		_, err := db.Exec(`UPDATE amadeus_go_action_ownership SET lease_digest=? WHERE action_id=?`, strings.Repeat("0", 64), id)
		return json.RawMessage(`{"known":"old owner cannot overwrite a different lease"}`), err
	}}
	manager := New()
	defer manager.Close()
	if _, err = manager.Execute(ctx, scope, id); err == nil {
		t.Fatal("ownership conflict acknowledged")
	}
	if len(manager.errors) != 1 || len(manager.pending) != 0 {
		t.Fatal("real conflict confused with a locally deliverable acknowledgement")
	}
	if err = manager.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err = manager.Close(); err == nil {
		t.Fatal("local flush swallowed unrelated ownership error")
	}
}
