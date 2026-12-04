package taskstore

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	s, err := Initialize(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, root
}
func request(id string) Request {
	return Request{RequestID: id, ApplicationID: "bridge:notes", SessionID: "session"}
}

func TestPythonFingerprintCompatibility(t *testing.T) {
	data, err := os.ReadFile("testdata/python-fingerprints.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Request   json.RawMessage `json:"request"`
		Canonical string          `json:"canonical"`
		SHA256    string          `json:"sha256"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		var r Request
		d := json.NewDecoder(bytes.NewReader(row.Request))
		d.UseNumber()
		if err := d.Decode(&r); err != nil {
			t.Fatal(err)
		}
		if err := r.Normalize(); err != nil {
			t.Fatal(err)
		}
		actual, err := legacyJSON(r)
		if err != nil {
			t.Fatal(err)
		}
		if string(actual) != row.Canonical {
			t.Fatalf("canonical JSON changed\ngot  %s\nwant %s", actual, row.Canonical)
		}
		fp, err := fingerprint(r)
		if err != nil || fp != row.SHA256 {
			t.Fatal("legacy request receipt no longer matches", err, fp)
		}
	}
}
func TestConcurrentAdmissionIsIdempotent(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	r := request("same-request")
	var created atomic.Int64
	var wg sync.WaitGroup
	errors := make(chan error, 32)
	ids := make(chan string, 32)
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			task, newTask, err := s.Admit(ctx, r, nil)
			if err != nil {
				errors <- err
				return
			}
			if newTask {
				created.Add(1)
			}
			ids <- task.ID
		}()
	}
	wg.Wait()
	close(errors)
	close(ids)
	for err := range errors {
		t.Fatal(err)
	}
	if created.Load() != 1 {
		t.Fatal("external work would be submitted twice", created.Load())
	}
	first := ""
	for id := range ids {
		if first == "" {
			first = id
		}
		if first != id {
			t.Fatal("retries did not return the same receipt")
		}
	}
	r.Prompt = "different"
	if _, _, err := s.Admit(ctx, r, nil); err == nil {
		t.Fatal("same id used for different input")
	}
	other := request("same-request")
	other.ApplicationID = "bridge:video"
	if _, newTask, err := s.Admit(ctx, other, nil); err != nil || !newTask {
		t.Fatal("other application scope collided", err)
	}
}
func TestTransitionCASAndRecoveryReadback(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	task, _, err := s.Admit(ctx, request("one"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, "queued", func(t *Task) error { t.Status = "running"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, "queued", func(t *Task) error { t.Status = "running"; return nil }); err == nil {
		t.Fatal("execution claimed twice")
	}
	events, err := s.Events(ctx, task.ID, 0)
	if err != nil || len(events) != 1 {
		t.Fatal(events, err)
	}
	after, err := s.Events(ctx, task.ID, events[0].Sequence)
	if err != nil || len(after) != 0 {
		t.Fatal("event cursor replayed old event", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Find(ctx, task.Request.ApplicationID, task.Request.SessionID, task.Request.RequestID)
	if err != nil || got.ID != task.ID || got.Status != "running" {
		t.Fatal("persistent receipt missing", err, got)
	}
	if _, err := Open(ctx, root); err == nil {
		t.Fatal("second worker acquired same state")
	}
}
func TestConfigurationCASAndAdmissionGate(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if _, err := s.SaveConfig(ctx, "settings", json.RawMessage(`{"enabled":true}`), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveConfig(ctx, "settings", json.RawMessage(`{"enabled":false}`), 0); err == nil {
		t.Fatal("stale config overwrote newer value")
	}
	if _, err := s.SaveConfig(ctx, "lifecycle:bridge:notes", json.RawMessage(`{"paused":true,"operation":"stop"}`), 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Admit(ctx, request("blocked"), nil); err == nil {
		t.Fatal("paused application accepted work")
	}
	r := request("other-app")
	r.ApplicationID = "bridge:video"
	if _, _, err := s.Admit(ctx, r, nil); err != nil {
		t.Fatal("unrelated app was stopped", err)
	}
}
