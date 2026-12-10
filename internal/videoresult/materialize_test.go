package videoresult

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

var syntheticVideo = []byte("\x00\x00\x00\x18ftypmp42synthetic-original-video")

const appID = "visual-workshop"

func fixture(t *testing.T) (*Stager, *resources.Library, string) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	store, e := taskstore.Initialize(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	library, e := resources.Initialize(root, store)
	if e != nil {
		t.Fatal(e)
	}
	s, e := Initialize(filepath.Join(root, "video-results"), library)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, library, root
}
func allow(context.Context) error               { return nil }
func observed(taskstore.ModelObservation) error { return nil }
func fakeDownload(counter *atomic.Int32, body []byte, err error) func(context.Context, string, io.Writer, func(context.Context) error) (downloadFacts, error) {
	return func(ctx context.Context, url string, w io.Writer, auth func(context.Context) error) (downloadFacts, error) {
		counter.Add(1)
		if e := auth(ctx); e != nil {
			return downloadFacts{}, e
		}
		n, e := w.Write(body)
		if e != nil {
			return downloadFacts{}, e
		}
		sum := digest(body[:n])
		d := downloadFacts{URL: url, HTTPStatus: 200, ReadBytes: int64(n), WrittenBytes: int64(n), ReadSHA256: sum, WrittenSHA256: sum, StreamComplete: err == nil, MediaValid: err == nil, Authorized: true, TransferVerified: err == nil, Kind: "video", MIME: "video/mp4", Extension: ".mp4"}
		return d, err
	}
}
func assertOriginal(t *testing.T, s *Stager, id string, want []byte) {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(s.path, id+".media"))
	if e != nil || !bytes.Equal(raw, want) {
		t.Fatal("sole local original changed or disappeared")
	}
	info, e := os.Stat(filepath.Join(s.path, id+".media"))
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("original permissions not private")
	}
}
func TestMaterializeActualLibraryAndRestartLocalRecovery(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	var calls atomic.Int32
	s.download = fakeDownload(&calls, syntheticVideo, nil)
	var records []taskstore.ModelObservation
	capture := func(o taskstore.ModelObservation) error {
		if len(o.Partial) != 0 || o.Problem != nil || o.Interrupted || len(o.Private) > recordLimit {
			t.Error("materializer fabricated task facts/public output")
		}
		records = append(records, o)
		return nil
	}
	got, e := s.Materialize(context.Background(), id, appID, "https://result.example/private-signed", allow, capture)
	if e != nil {
		t.Fatal(e)
	}
	if got.ID != ResourceID(id) || got.ApplicationID != appID || got.SHA256 != digest(syntheticVideo) || got.ByteSize != int64(len(syntheticVideo)) || calls.Load() != 1 {
		t.Fatal("wrong resource receipt")
	}
	assertOriginal(t, s, id, syntheticVideo)
	if len(records) < 3 {
		t.Fatal("missing private before-publication observations")
	}
	for _, r := range records {
		if bytes.Contains(r.Private, []byte(s.path)) {
			t.Fatal("absolute staging path in private observation")
		}
	}
	s.Close()
	reopened, e := Open(s.path, library)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	reopened.download = func(context.Context, string, io.Writer, func(context.Context) error) (downloadFacts, error) {
		t.Fatal("Recover performed network")
		return downloadFacts{}, nil
	}
	again, e := reopened.Recover(context.Background(), id, appID, allow, observed)
	if e != nil || again != got {
		t.Fatal("local restart recovery lost immutable resource")
	}
	assertOriginal(t, reopened, id, syntheticVideo)
}
func TestPartialAndObserverFailureNeverRedownload(t *testing.T) {
	t.Run("partial", func(t *testing.T) {
		s, _, _ := fixture(t)
		id := uuid.NewString()
		var calls atomic.Int32
		s.download = fakeDownload(&calls, syntheticVideo, errors.New("private-url"))
		if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/partial", allow, observed); e == nil {
			t.Fatal("partial download published")
		}
		assertOriginal(t, s, id, syntheticVideo)
		if _, e := s.Recover(context.Background(), id, appID, allow, observed); e == nil {
			t.Fatal("partial promoted during recovery")
		}
		if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/partial", allow, observed); e == nil {
			t.Fatal("partial redownloaded")
		}
		if calls.Load() != 1 {
			t.Fatal("network retried")
		}
	})
	t.Run("complete-observation-unconfirmed", func(t *testing.T) {
		s, library, _ := fixture(t)
		id := uuid.NewString()
		var calls atomic.Int32
		s.download = fakeDownload(&calls, syntheticVideo, nil)
		observe := func(o taskstore.ModelObservation) error {
			var envelope struct {
				VideoResult record `json:"video_result"`
			}
			json.Unmarshal(o.Private, &envelope)
			if envelope.VideoResult.Phase == "complete" {
				return errors.New("private-observer-path")
			}
			return nil
		}
		if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/file", allow, observe); e == nil {
			t.Fatal("unobserved bytes published")
		}
		if f, _, e := library.Content(context.Background(), ResourceID(id)); e == nil {
			f.Close()
			t.Fatal("resource published before observation")
		}
		s.download = func(context.Context, string, io.Writer, func(context.Context) error) (downloadFacts, error) {
			t.Fatal("complete recovery redownloaded")
			return downloadFacts{}, nil
		}
		got, e := s.Recover(context.Background(), id, appID, allow, observed)
		if e != nil || got.ID != ResourceID(id) || calls.Load() != 1 {
			t.Fatal("complete local recovery failed")
		}
	})
}

type wrappedResources struct {
	Resources
	put  func(context.Context, io.Reader, string, string, string, string) (protocol.Resource, error)
	puts atomic.Int32
}

func (w *wrappedResources) Put(ctx context.Context, r io.Reader, name, mime, app, id string) (protocol.Resource, error) {
	w.puts.Add(1)
	return w.put(ctx, r, name, mime, app, id)
}
func TestPutUnknownOnlyReadsAcknowledgementAndNeverRetries(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(map[bool]string{false: "not-acknowledged", true: "committed-error"}[committed], func(t *testing.T) {
			s, library, _ := fixture(t)
			id := uuid.NewString()
			var calls atomic.Int32
			s.download = fakeDownload(&calls, syntheticVideo, nil)
			wrapper := &wrappedResources{Resources: library}
			wrapper.put = func(ctx context.Context, r io.Reader, name, mime, app, id string) (protocol.Resource, error) {
				if committed {
					out, e := library.Put(ctx, r, name, mime, app, id)
					if e != nil {
						return out, e
					}
					return out, errors.New("ack lost")
				}
				return protocol.Resource{}, errors.New("unknown library state")
			}
			s.resources = wrapper
			got, e := s.Materialize(context.Background(), id, appID, "https://result.example/file", allow, observed)
			if committed {
				if e != nil || got.ID != ResourceID(id) {
					t.Fatal("confirmed immutable receipt discarded")
				}
			} else {
				if e == nil {
					t.Fatal("unknown receipt treated as success")
				}
				if _, e = s.Recover(context.Background(), id, appID, allow, observed); e == nil {
					t.Fatal("missing acknowledgement replayed")
				}
				if wrapper.puts.Load() != 1 || calls.Load() != 1 {
					t.Fatal("unknown publication retried")
				}
				r, _, e := s.load(id, appID)
				if e != nil {
					t.Fatal(e)
				}
				expected, e := expectedResource(r)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = library.Put(context.Background(), bytes.NewReader(syntheticVideo), expected.Name, expected.MIMEType, expected.ApplicationID, expected.ID); e != nil {
					t.Fatal(e)
				}
				got, e = s.Recover(context.Background(), id, appID, allow, observed)
				if e != nil || got != expected {
					t.Fatal("later true library acknowledgement not reconciled")
				}
			}
			if wrapper.puts.Load() != 1 || calls.Load() != 1 {
				t.Fatal("library or download replayed")
			}
			assertOriginal(t, s, id, syntheticVideo)
		})
	}
}
func TestLateRevocationReturnsNoPublicResourceAndKeepsOriginal(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	var calls atomic.Int32
	var revoked atomic.Bool
	s.download = fakeDownload(&calls, syntheticVideo, nil)
	wrapper := &wrappedResources{Resources: library}
	wrapper.put = func(ctx context.Context, r io.Reader, name, mime, app, id string) (protocol.Resource, error) {
		out, e := library.Put(ctx, r, name, mime, app, id)
		revoked.Store(true)
		return out, e
	}
	s.resources = wrapper
	auth := func(context.Context) error {
		if revoked.Load() {
			return errors.New("private-grant")
		}
		return nil
	}
	got, e := s.Materialize(context.Background(), id, appID, "https://result.example/file", auth, observed)
	if e == nil || got.ID != "" {
		t.Fatal("late-revoked resource leaked to caller")
	}
	assertOriginal(t, s, id, syntheticVideo)
	revoked.Store(false)
	got, e = s.Recover(context.Background(), id, appID, auth, observed)
	if e != nil || got.ID != ResourceID(id) || wrapper.puts.Load() != 1 {
		t.Fatal("confirmed retained result did not recover locally")
	}
}
func TestChangedBytesDuringPutCannotCommitResource(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	originalPath := filepath.Join(s.path, id+".media")
	var calls atomic.Int32
	s.download = fakeDownload(&calls, syntheticVideo, nil)
	wrapper := &wrappedResources{Resources: library}
	wrapper.put = func(ctx context.Context, r io.Reader, name, mime, app, id string) (protocol.Resource, error) {
		changed := bytes.Clone(syntheticVideo)
		changed[len(changed)-1] ^= 1
		if e := os.WriteFile(originalPath, changed, 0600); e != nil {
			t.Fatal(e)
		}
		return library.Put(ctx, r, name, mime, app, id)
	}
	s.resources = wrapper
	if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/file", allow, observed); e == nil {
		t.Fatal("mutated original published")
	}
	if f, _, e := library.Content(context.Background(), ResourceID(id)); e == nil {
		f.Close()
		t.Fatal("resource library committed failed verified-reader EOF")
	}
}
func TestForeignReceiptAndInputBindingNeverAdopted(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	if _, e := library.Put(context.Background(), strings.NewReader("foreign-content"), "foreign.mp4", "video/mp4", "other-app", ResourceID(id)); e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int32
	s.download = fakeDownload(&calls, syntheticVideo, nil)
	if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/file", allow, observed); e == nil {
		t.Fatal("foreign application resource adopted")
	}
	if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/other", allow, observed); e == nil {
		t.Fatal("changed source URL binding accepted")
	}
	if _, e := s.Recover(context.Background(), id, "other-app", allow, observed); e == nil {
		t.Fatal("cross-application original recovered")
	}
	if calls.Load() != 1 {
		t.Fatal("binding conflict performed network")
	}
}
