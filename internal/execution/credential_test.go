package execution

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestQueuedTaskRechecksOriginalCredentialWithoutExposingOrReplacingIt(t *testing.T) {
	d := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }}
	b, input := brokerFixture(t, d)
	var revoked atomic.Bool
	b.AuthorizeCredential = func(ctx context.Context, id string) error {
		if id != "original-key" && id != "replacement-key" {
			return fault.New(401, "unauthorized", "invalid test credential")
		}
		if id == "original-key" && revoked.Load() {
			return fault.New(401, "unauthorized", "revoked")
		}
		return nil
	}
	for range cap(b.gate) {
		b.gate <- struct{}{}
	}
	task, err := b.Submit(taskstore.WithCredential(context.Background(), "original-key"), input)
	if err != nil || task.CredentialID != "original-key" {
		t.Fatal("credential not bound", err)
	}
	public, _ := json.Marshal(task.Public())
	if strings.Contains(string(public), "original-key") || strings.Contains(string(public), "go_credential_id") {
		t.Fatal("private binding exposed")
	}
	revoked.Store(true)
	replayed, err := b.Submit(taskstore.WithCredential(context.Background(), "replacement-key"), input)
	if err != nil || replayed.ID != task.ID || replayed.CredentialID != "original-key" {
		t.Fatal("retry replaced original authority", err)
	}
	<-b.gate
	settled := awaitTerminal(t, b, task.ID)
	if settled.Status != "cancelled" || d.calls.Load() != 0 {
		t.Fatal("revoked queued key dispatched", settled.Status, d.calls.Load())
	}
	if _, err := b.Submit(taskstore.WithCredential(context.Background(), "original-key"), input); err == nil {
		t.Fatal("revoked key could replay")
	}
}

func TestQueuedCredentialFailsClosedAfterRecoveryWithoutVerifier(t *testing.T) {
	d := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }}
	b, input := brokerFixture(t, d)
	if _, err := b.Submit(taskstore.WithCredential(context.Background(), "missing-verifier"), input); err == nil {
		t.Fatal("unverified credential admitted")
	}

	task, _, err := b.Store.Admit(taskstore.WithCredential(context.Background(), "missing-verifier"), input, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ResumeNativeQueue(context.Background()); err != nil {
		t.Fatal(err)
	}
	settled := awaitTerminal(t, b, task.ID)
	if settled.Status != "cancelled" || d.calls.Load() != 0 {
		t.Fatal("recovery dispatched unverified credential")
	}
}
