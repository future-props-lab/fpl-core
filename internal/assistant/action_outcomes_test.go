package assistant

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func confirmedAction(t *testing.T) (*Store, Records, OwnedAction, string, string) {
	t.Helper()
	s, r, root := fixture(t)
	ctx := context.Background()
	conversation, err := r.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := approvedFile(t, r, conversation.ID, "write_work_file", "committed once")
	owned, _, err := r.ClaimApprovedAction(ctx, conversation.ID, id, "confirmed-boot", WorkFileAction)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owned.ExecuteWorkFile(ctx); err != nil {
		t.Fatal(err)
	}
	return s, r, owned, root, conversation.ID
}
func TestActionOutcomeRetainsExactResultAcrossSQLiteCloseAndStartup(t *testing.T) {
	s, _, owned, root, conversation := confirmedAction(t)
	ctx := context.Background()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	result := json.RawMessage(`{"accepted":9007199254740993,"decimal":1.0,"output":"已完成"}`)
	if _, err := owned.Finish(ctx, "completed", result); err == nil {
		t.Fatal("closed SQL acknowledged")
	}
	path, _ := actionOutcomePath(root, owned.id)
	receipt, err := readActionOutcome(path)
	if err != nil || string(receipt.Result) != string(result) {
		t.Fatal("actual result lost or rounded", receipt, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("receipt permissions", info, err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.RecoverOwnedActions(ctx, "next-boot"); err != nil {
		t.Fatal(err)
	}
	r, _ := reopened.Records("account-a", "account-a")
	detail, err := r.Detail(ctx, conversation)
	if err != nil || len(detail.Actions) != 1 || !strings.Contains(string(detail.Actions[0]), `"status":"completed"`) || !strings.Contains(string(detail.Actions[0]), `9007199254740993`) || !strings.Contains(string(detail.Actions[0]), `1.0`) {
		t.Fatal("startup replaced confirmed result with generic unknown", detail, err)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("confirmed delivery journal not cleaned", err)
	}
	if _, _, err = r.ClaimApprovedAction(ctx, conversation, owned.id, "new-boot", WorkFileAction); err == nil {
		t.Fatal("delivered result reopened execution")
	}
}
func TestActionOutcomeIgnoredOrRejectedSQLKeepsResultAndRetirementAtomic(t *testing.T) {
	for _, mode := range []string{"action-ignore", "retire-ignore", "retire-abort"} {
		t.Run(mode, func(t *testing.T) {
			s, _, owned, root, conversation := confirmedAction(t)
			ctx := context.Background()
			if _, err := s.db.Exec(`CREATE TABLE action_delivery_audit(action_id TEXT); CREATE TRIGGER count_action_delivery AFTER UPDATE OF status ON amadeus_actions WHEN NEW.status='completed' BEGIN INSERT INTO action_delivery_audit VALUES(NEW.id); END;`); err != nil {
				t.Fatal(err)
			}
			trigger := `CREATE TRIGGER hold_action_delivery BEFORE UPDATE OF status ON amadeus_actions WHEN NEW.status='completed' BEGIN SELECT RAISE(IGNORE); END`
			if mode == "retire-ignore" {
				trigger = `CREATE TRIGGER hold_action_delivery BEFORE UPDATE OF retired_at ON amadeus_go_action_ownership BEGIN SELECT RAISE(IGNORE); END`
			}
			if mode == "retire-abort" {
				trigger = `CREATE TRIGGER hold_action_delivery BEFORE UPDATE OF retired_at ON amadeus_go_action_ownership BEGIN SELECT RAISE(ABORT,'hold'); END`
			}
			if _, err := s.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			result := json.RawMessage(`{"known":"actual-side-effect","id":9007199254740993}`)
			if _, err := owned.Finish(ctx, "completed", result); err == nil {
				t.Fatal("ignored/rejected SQL acknowledged")
			}
			var status string
			var retired *string
			if err := s.db.QueryRow(`SELECT a.status,o.retired_at FROM amadeus_actions a JOIN amadeus_go_action_ownership o ON o.action_id=a.id WHERE a.id=?`, owned.id).Scan(&status, &retired); err != nil || status != "running" || retired != nil {
				t.Fatal("result and retirement partially committed", status, retired, err)
			}
			path, _ := actionOutcomePath(root, owned.id)
			receipt, err := readActionOutcome(path)
			if err != nil || string(receipt.Result) != string(result) {
				t.Fatal("accepted observation discarded", receipt, err)
			}
			if _, err = s.db.Exec(`DROP TRIGGER hold_action_delivery`); err != nil {
				t.Fatal(err)
			}
			if err = s.FlushActionOutcomes(ctx); err != nil {
				t.Fatal(err)
			}
			// Simulate the process ending after SQL commit but before receipt cleanup.
			if err = privatefile.JSON(path, receipt); err != nil {
				t.Fatal(err)
			}
			if err = s.FlushActionOutcomes(ctx); err != nil {
				t.Fatal(err)
			}
			var deliveries int
			if err = s.db.QueryRow(`SELECT count(*) FROM action_delivery_audit`).Scan(&deliveries); err != nil || deliveries != 1 {
				t.Fatal("confirmation delivered more than once", deliveries, err)
			}
			if _, err = owned.Finish(ctx, "completed", result); err != nil {
				t.Fatal("same live acknowledgement not idempotent", err)
			}
			if _, _, err = owned.records.ClaimApprovedAction(ctx, conversation, owned.id, "new-boot", WorkFileAction); err == nil {
				t.Fatal("delivered action replayed")
			}
		})
	}
}
func TestActionOutcomeUnknownAndConflictingEvidenceCannotGrantExecution(t *testing.T) {
	s, _, owned, root, _ := confirmedAction(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`CREATE TRIGGER hold_action_delivery BEFORE UPDATE OF status ON amadeus_actions WHEN NEW.status='unknown' BEGIN SELECT RAISE(ABORT,'hold'); END`); err != nil {
		t.Fatal(err)
	}
	partial := json.RawMessage(`{"output":"actual partial","result_id":9007199254740993}`)
	if _, err := owned.Finish(ctx, "unknown", partial); err == nil {
		t.Fatal("fault injection failed")
	}
	path, _ := actionOutcomePath(root, owned.id)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Finish(ctx, "completed", json.RawMessage(`{"not":"same observation"}`)); err == nil {
		t.Fatal("new observation replaced original unknown")
	}
	kept, _ := os.ReadFile(path)
	if string(kept) != string(original) {
		t.Fatal("conflicting finish rewrote old evidence")
	}
	if _, err = s.db.Exec(`DROP TRIGGER hold_action_delivery`); err != nil {
		t.Fatal(err)
	}
	if err = s.FlushActionOutcomes(ctx); err != nil {
		t.Fatal(err)
	}
	action, err := owned.records.action(ctx, s.db, owned.conversation, owned.id)
	if err != nil || !strings.Contains(string(action), `"status":"unknown"`) || !strings.Contains(string(action), "actual partial") {
		t.Fatal("unknown result promoted or partial lost", string(action), err)
	}
	// A copied journal with another lease, unknown schema or wrong basename is
	// retained and rejected; it is never a new claim or silently deleted.
	receipt, _ := owned.outcomeReceipt("unknown", partial)
	receipt.Schema = 77
	if err = privatefile.JSON(path, receipt); err != nil {
		t.Fatal(err)
	}
	if err = s.FlushActionOutcomes(ctx); err == nil {
		t.Fatal("unknown receipt schema adopted")
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal("unknown receipt deleted", err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	receipt.Schema = 1
	receipt.Lease = strings.Repeat("0", 64)
	if err = privatefile.JSON(path, receipt); err != nil {
		t.Fatal(err)
	}
	if err = s.FlushActionOutcomes(ctx); err == nil {
		t.Fatal("foreign private lease adopted")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
