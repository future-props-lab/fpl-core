package assistant

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"os"
	"path/filepath"
	"testing"
)

func TestTransferredConversationCanContinue(t *testing.T) {
	ctx := context.Background()
	a, from := historyTestStore(t)
	b, to := historyTestStore(t)
	old, _ := a.Records("source", "source")
	c, e := old.Create(ctx)
	if e != nil {
		t.Fatal(e)
	}
	rev := c.Revision
	if _, e = old.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: &rev, Role: "user", Content: "before"}); e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join("workspaces", c.ID, "imports")
	if e = os.MkdirAll(filepath.Join(from, dir), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(from, dir, "sample.txt"), []byte("hello"), 0600); e != nil {
		t.Fatal(e)
	}
	if n, e := TransferConversations(ctx, from, to, "source", "target"); e != nil || n != 1 {
		t.Fatalf("transfer %d %v", n, e)
	}
	if b.HistoryReadOnly(c.ID) {
		t.Fatal("read only")
	}
	if v, e := os.ReadFile(filepath.Join(to, dir, "sample.txt")); e != nil || string(v) != "hello" {
		t.Fatal("file not preserved", e)
	}
	current, _ := b.Records("target", "target")
	conv, e := current.get(ctx, b.db, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = current.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: &conv.Revision, Role: "user", Content: "after"}); e != nil {
		t.Fatal(e)
	}
}

func TestTransferredApprovalCannotReplayAndOriginalStaysIntact(t *testing.T) {
	ctx := context.Background()
	source, _, _, from := historyTestSource(t)
	if _, err := source.db.Exec("UPDATE amadeus_runs SET status='waiting_approval'"); err != nil {
		t.Fatal(err)
	}
	target, to := historyTestStore(t)
	if _, err := TransferConversations(ctx, from, to, "original-account", "new-owner"); err != nil {
		t.Fatal(err)
	}
	var original, copied string
	if err := source.db.QueryRow("SELECT status FROM amadeus_runs LIMIT 1").Scan(&original); err != nil {
		t.Fatal(err)
	}
	if err := target.db.QueryRow("SELECT status FROM amadeus_runs LIMIT 1").Scan(&copied); err != nil {
		t.Fatal(err)
	}
	if original != "waiting_approval" || copied != "cancelled" {
		t.Fatal("approval authority or source history changed")
	}
	var live int
	if err := target.db.QueryRow("SELECT count(*) FROM amadeus_runs WHERE active_owner_key IS NOT NULL").Scan(&live); err != nil || live != 0 {
		t.Fatal("executor ownership retained", err)
	}
}
