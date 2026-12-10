package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type fakeCore struct {
	puts, submits, finds, cancels int
	loseUpload, loseSubmit, hide  bool
	resource                      protocol.Resource
	task                          protocol.Task
}

func (f *fakeCore) ApplicationID() string { return "dsh-audio-annotation" }
func (f *fakeCore) PutResource(_ context.Context, _, name, mime string, b []byte) (protocol.Resource, error) {
	f.puts++
	sum := sha256.Sum256(b)
	f.resource = protocol.Resource{ID: "resource", ApplicationID: f.ApplicationID(), Name: name, MIMEType: mime, SHA256: hex.EncodeToString(sum[:]), ByteSize: int64(len(b))}
	if f.loseUpload {
		return protocol.Resource{}, errors.New("ack lost")
	}
	return f.resource, nil
}
func (f *fakeCore) FindResource(context.Context, string, string, string, string, int64) (*protocol.Resource, error) {
	if f.resource.ID == "" || f.hide {
		return nil, nil
	}
	return &f.resource, nil
}
func (f *fakeCore) Submit(_ context.Context, _ string, r protocol.Execution) (protocol.Task, error) {
	f.submits++
	f.task = protocol.Task{ID: "task", Request: r, Status: "completed", Text: "candidate"}
	if f.loseSubmit {
		return protocol.Task{}, errors.New("ack lost")
	}
	return f.task, nil
}
func (f *fakeCore) FindTask(context.Context, string, string, string) (*protocol.Task, error) {
	f.finds++
	if f.task.ID == "" || f.hide {
		return nil, nil
	}
	return &f.task, nil
}
func (f *fakeCore) Task(context.Context, string, string) (protocol.Task, error) { return f.task, nil }
func (f *fakeCore) CancelTask(context.Context, string, string) (protocol.Task, error) {
	f.cancels++
	return f.task, nil
}
func fixture(t *testing.T) (*Store, Envelope, []byte, string) {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Initialize(ctx, root); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	b := []byte("synthetic wav")
	sum := sha256.Sum256(b)
	fingerprint := hex.EncodeToString(sum[:])
	return store, Envelope{Request: protocol.Execution{ApplicationID: "dsh-audio-annotation", RequestID: "attempt", SessionID: "session", Capability: "speech_recognition", Parameters: map[string]any{"large": json.Number("9007199254740993")}}, Input: Input{SHA256: fingerprint, Bytes: int64(len(b)), Name: "segment.wav", MIME: "audio/wav"}}, b, fingerprint
}
func TestLostAcknowledgementsAreQueriedWithoutRepeatingSideEffects(t *testing.T) {
	for _, phase := range []string{"upload", "submit"} {
		t.Run(phase, func(t *testing.T) {
			store, envelope, b, fp := fixture(t)
			core := &fakeCore{loseUpload: phase == "upload", loseSubmit: phase == "submit"}
			runner := Runner{store, core}
			ctx := context.Background()
			_, permit, err := store.AdmitOwned(ctx, "owner", "attempt", fp, envelope, nil)
			if err != nil || permit == nil {
				t.Fatal("admission", err)
			}
			if _, err := runner.StartOwned(ctx, "token", permit, b); err == nil {
				t.Fatal("lost acknowledgement accepted")
			}
			core.hide = true
			if _, err := runner.StartOwned(ctx, "token", permit, b); err == nil {
				t.Fatal("missing receipt must stay unknown")
			}
			core.hide = false
			record, err := runner.StartOwned(ctx, "token", permit, b)
			if err != nil {
				t.Fatal(err)
			}
			if record.Status != "bound" || core.puts != 1 || core.submits != 1 {
				t.Fatalf("replayed side effect: %+v puts=%d submits=%d", record, core.puts, core.submits)
			}
			if record.Envelope.Request.Parameters["large"] != json.Number("9007199254740993") {
				t.Fatal("number precision lost")
			}
			completed, err := runner.Complete(ctx, "owner", "attempt", map[string]string{"text": "candidate"})
			if err != nil {
				t.Fatal(err)
			}
			replay, err := runner.Start(ctx, "token", "owner", "attempt", fp, Envelope{}, nil)
			if err != nil || replay.Status != "completed" || string(replay.Envelope.Value) != string(completed.Envelope.Value) {
				t.Fatal(replay, err)
			}
			if _, err := runner.Start(ctx, "other", "another", "attempt", fp, envelope, b); err == nil {
				t.Fatal("cross-owner receipt accepted")
			}
		})
	}
}
func TestMismatchedInputNeverUploadsAndLegacyIsNotReplayed(t *testing.T) {
	store, envelope, _, fp := fixture(t)
	core := &fakeCore{}
	runner := Runner{store, core}
	ctx := context.Background()
	if _, err := runner.Start(ctx, "token", "owner", "attempt", fp, envelope, []byte("wrong")); err == nil || core.puts != 0 || core.submits != 0 {
		t.Fatal("mismatched input sent")
	}
	if _, err := store.db.ExecContext(ctx, "INSERT INTO dispatch VALUES('legacy','owner',?,'sending',NULL,?)", fp, `{"text":"old private result"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Start(ctx, "token", "owner", "legacy", fp, envelope, nil); err == nil || core.submits != 0 {
		t.Fatal("legacy request was repeated")
	}
}
