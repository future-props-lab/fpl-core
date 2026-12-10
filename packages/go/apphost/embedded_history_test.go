package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"os"
	"path/filepath"
	"testing"
)

type testHistoryProvider struct {
	*switchProvider
	calls int
}

func (p *testHistoryProvider) MigrateHistory(_ context.Context, c EmbeddedConfig, source string) (EmbeddedHistoryReceipt, error) {
	p.calls++
	return EmbeddedHistoryReceipt{State: "test", Conversations: 3, UnknownJobs: 1}, nil
}
func TestSupplementalHistoryRequiresStoppedEmbeddedOwnerAndPreservesActualSaveEvidence(t *testing.T) {
	root, d, source := switchFixture(t)
	ctx := context.Background()
	provider := &testHistoryProvider{switchProvider: source}
	d.Embedded = provider
	if e := d.MigratePublicHistory(ctx, root, "/explicit/source", 9363); e == nil || provider.calls != 0 {
		t.Fatal("external root admitted history")
	}
	if e := d.MigrateEmbedded(ctx, root, "/explicit/source", 9363); e != nil {
		t.Fatal(e)
	}
	owner, e := d.owned(root)
	if e != nil {
		t.Fatal(e)
	}
	owner.Editors = true
	os.WriteFile(filepath.Join(root, "go-owner.json"), switchBytes(owner), 0600)
	before, _ := os.ReadFile(filepath.Join(root, "retained-business"))
	if e = d.MigratePublicHistory(ctx, root, "/explicit/source", 9363); e == nil || provider.calls != 0 {
		t.Fatal("missing save barrier accepted")
	}
	state := editorState{Schema: 1, Phase: "ready", Operation: "actual-saved-stop", Sessions: map[string]editorLease{"saved-window": {Owner: "original-account", Ack: "actual-saved-stop"}}}
	raw := switchBytes(state)
	os.WriteFile(filepath.Join(root, "hub-lifecycle.json"), raw, 0600)
	lock, e := lifecycle.Acquire(root)
	if e != nil {
		t.Fatal(e)
	}
	if e = d.MigratePublicHistory(ctx, root, "/explicit/source", 9363); e == nil {
		t.Fatal("running owner lock bypassed")
	}
	lock.Close()
	if e = d.MigratePublicHistory(ctx, root, "/explicit/source", 9363); e != nil || provider.calls != 1 {
		t.Fatal(e, provider.calls)
	}
	after, _ := os.ReadFile(filepath.Join(root, "retained-business"))
	saved, _ := os.ReadFile(filepath.Join(root, "hub-lifecycle.json"))
	if string(after) != string(before) || string(saved) != string(raw) {
		t.Fatal("supplement replaced business or save evidence")
	}
}
