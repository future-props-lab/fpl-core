package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestTranscriptionImportHasAnExplicitBoundedProjection(t *testing.T) {
	b, _, owner := businessFixture(t)
	ctx := context.Background()
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	original, err := tenant.Resources.Put(ctx, strings.NewReader("synthetic recording"), "original.wav", "audio/wav", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := tenant.Store.Admit(ctx, protocol.Execution{ApplicationID: "core", RequestID: "transcript", Capability: "speech_recognition", ResourceIDs: []string{original.ID}}, json.RawMessage(`{"credential_ref":"private-synthetic-credential"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transcriptionSource(ctx, tenant, "dsh-audio-annotation", task.ID); err == nil {
		t.Fatal("unfinished task imported")
	}
	_, err = tenant.Store.Transition(ctx, task.ID, "queued", func(task *taskstore.Task) error {
		task.Status = "completed"
		task.Text = "synthetic transcript"
		task.Result = json.RawMessage(`{"text":"synthetic transcript","segments":[{"speaker":"A","start_ms":0,"end_ms":1000,"text":"synthetic"}],"private":"never-export"}`)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	source, err := transcriptionSource(ctx, tenant, "dsh-audio-annotation", task.ID)
	if err != nil || source.Resource != original || len(source.Segments) != 1 {
		t.Fatal(source, err)
	}
	raw, _ := json.Marshal(source)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "never-export") {
		t.Fatal("private task snapshot exported")
	}
	if _, err := transcriptionSource(ctx, tenant, "dsh-thought-workshop", task.ID); err == nil {
		t.Fatal("source capability implicitly expanded to another application")
	}
	account, err := b.Identity.Store.CreatePrepared(ctx, "other", "Other", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Tenants.Open(ctx, account)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transcriptionSource(ctx, other, "dsh-audio-annotation", task.ID); err == nil {
		t.Fatal("cross-account original imported")
	}
}
