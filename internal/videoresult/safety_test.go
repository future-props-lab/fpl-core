package videoresult

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/google/uuid"
)

func keepComplete(t *testing.T, s *Stager, id string) {
	t.Helper()
	var calls atomic.Int32
	s.download = fakeDownload(&calls, syntheticVideo, nil)
	observer := func(o taskstore.ModelObservation) error {
		var envelope struct {
			VideoResult record `json:"video_result"`
		}
		if json.Unmarshal(o.Private, &envelope) != nil {
			t.Fatal("invalid private observation")
		}
		if envelope.VideoResult.Phase == "complete" {
			return errors.New("pause before first publish")
		}
		return nil
	}
	if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/file", allow, observer); e == nil {
		t.Fatal("fixture did not pause before publishing")
	}
}
func TestDifferentTasksCanStageConcurrently(t *testing.T) {
	s, _, _ := fixture(t)
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	base := fakeDownload(&calls, syntheticVideo, nil)
	s.download = func(ctx context.Context, u string, w io.Writer, a func(context.Context) error) (downloadFacts, error) {
		entered <- struct{}{}
		<-release
		return base(ctx, u, w, a)
	}
	var wg sync.WaitGroup
	var successes atomic.Int32
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := s.Materialize(context.Background(), uuid.NewString(), appID, "https://result.example/file", allow, observed); e == nil {
				successes.Add(1)
			}
		}()
	}
	allEntered := true
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			allEntered = false
		}
	}
	close(release)
	wg.Wait()
	if !allEntered || successes.Load() != 2 || calls.Load() != 2 {
		t.Fatal("unrelated video results were serialized or conflicted")
	}
}
func TestExplicitInitializationAndUnknownOriginalNeverAdopted(t *testing.T) {
	s, library, root := fixture(t)
	missing := filepath.Join(root, "missing")
	if _, e := Open(missing, library); e == nil {
		t.Fatal("Open initialized storage")
	}
	if _, e := os.Stat(missing); !os.IsNotExist(e) {
		t.Fatal("Open created missing directory")
	}
	empty := filepath.Join(root, "empty")
	os.Mkdir(empty, 0700)
	if _, e := Initialize(empty, library); e == nil {
		t.Fatal("Initialize adopted empty directory")
	}
	names, _ := os.ReadDir(empty)
	if len(names) != 0 {
		t.Fatal("existing empty directory modified")
	}
	id := uuid.NewString()
	unknown := []byte("unregistered sole original")
	os.WriteFile(filepath.Join(s.path, id+".media"), unknown, 0600)
	var calls atomic.Int32
	s.download = fakeDownload(&calls, syntheticVideo, nil)
	if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/file", allow, observed); e == nil {
		t.Fatal("unknown original adopted")
	}
	assertOriginal(t, s, id, unknown)
	if calls.Load() != 0 {
		t.Fatal("network ran despite unknown original")
	}
}
func TestRecoveryRejectsSymlinkCorruptBindingAndReplacedRoot(t *testing.T) {
	for _, kind := range []string{"media-symlink", "record-duplicate", "record-owner", "marker-changed", "root-replaced"} {
		t.Run(kind, func(t *testing.T) {
			s, library, _ := fixture(t)
			id := uuid.NewString()
			keepComplete(t, s, id)
			original := filepath.Join(s.path, id+".media")
			switch kind {
			case "media-symlink":
				os.Rename(original, original+".retained")
				if e := os.Symlink(id+".media.retained", original); e != nil {
					t.Fatal(e)
				}
			case "record-duplicate":
				path := filepath.Join(s.path, id+".json")
				raw, _ := os.ReadFile(path)
				raw = append([]byte(`{"version":1,`), raw[1:]...)
				os.WriteFile(path, raw, 0600)
			case "record-owner":
				path := filepath.Join(s.path, id+".json")
				raw, _ := os.ReadFile(path)
				raw = bytes.Replace(raw, []byte(appID), []byte("different-app"), 1)
				os.WriteFile(path, raw, 0600)
			case "marker-changed":
				raw, _ := json.Marshal(rootMarker{1, uuid.NewString()})
				os.WriteFile(filepath.Join(s.path, markerName), raw, 0600)
			case "root-replaced":
				os.Rename(s.path, s.path+"-retained")
				os.Mkdir(s.path, 0700)
				os.WriteFile(filepath.Join(s.path, "unknown"), []byte("keep"), 0600)
			}
			if _, e := s.Recover(context.Background(), id, appID, allow, observed); e == nil {
				t.Fatal("unsafe local recovery accepted")
			}
			if file, _, e := library.Content(context.Background(), ResourceID(id)); e == nil {
				file.Close()
				t.Fatal("invalid original registered")
			}
			if kind == "root-replaced" {
				raw, _ := os.ReadFile(filepath.Join(s.path, "unknown"))
				if string(raw) != "keep" {
					t.Fatal("unknown replacement directory changed")
				}
				raw, _ = os.ReadFile(filepath.Join(s.path+"-retained", id+".media"))
				if !bytes.Equal(raw, syntheticVideo) {
					t.Fatal("held original removed")
				}
			} else if kind == "media-symlink" {
				raw, _ := os.ReadFile(original + ".retained")
				if !bytes.Equal(raw, syntheticVideo) {
					t.Fatal("sole original removed")
				}
			}
		})
	}
}
func TestCancellationSavesPartialPrivatelyWithoutPublication(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	base := fakeDownload(&calls, syntheticVideo, nil)
	s.download = func(ctx context.Context, url string, w io.Writer, auth func(context.Context) error) (downloadFacts, error) {
		d, e := base(ctx, url, w, auth)
		cancel()
		d.TransferVerified = false
		d.Authorized = false
		return d, errors.Join(e, context.Canceled)
	}
	if _, e := s.Materialize(ctx, id, appID, "https://result.example/file", allow, observed); e == nil {
		t.Fatal("cancelled materialization published")
	}
	assertOriginal(t, s, id, syntheticVideo)
	r, _, e := s.load(id, appID)
	if e != nil || r.Phase != "partial" || r.Download.WrittenSHA256 != digest(syntheticVideo) {
		t.Fatal("cancelled context prevented private original receipt")
	}
	if f, _, e := library.Content(context.Background(), ResourceID(id)); e == nil {
		f.Close()
		t.Fatal("cancelled download registered")
	}
}
func TestSeparateStagersCannotDownloadOrPublishTwice(t *testing.T) {
	s, library, _ := fixture(t)
	second, e := Open(s.path, library)
	if e != nil {
		t.Fatal(e)
	}
	defer second.Close()
	id := uuid.NewString()
	var calls atomic.Int32
	s.download = fakeDownload(&calls, syntheticVideo, nil)
	second.download = fakeDownload(&calls, syntheticVideo, nil)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var successes atomic.Int32
	for _, candidate := range []*Stager{s, second} {
		wg.Add(1)
		go func(s *Stager) {
			defer wg.Done()
			<-start
			if _, e := s.Materialize(context.Background(), id, appID, "https://result.example/file", allow, observed); e == nil {
				successes.Add(1)
			}
		}(candidate)
	}
	close(start)
	wg.Wait()
	if calls.Load() != 1 || successes.Load() < 1 {
		t.Fatal("concurrent staging repeated download or lost all confirmations")
	}
	assertOriginal(t, s, id, syntheticVideo)
}
func TestStagingAndReceiptSizeLimitsRemain256MiB(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	file, e := s.root.OpenFile(id+".media", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	writer := boundedStagingWriter{file: file, written: resources.MaxBytes - 1}
	if _, e = writer.Write([]byte{1, 2}); e == nil {
		t.Fatal("staging writer allowed more than 256MiB")
	}
	info, _ := file.Stat()
	if info.Size() != 0 {
		t.Fatal("oversize chunk partially modified original")
	}
	r := record{TaskID: id, ApplicationID: appID, ResourceID: ResourceID(id), Download: &downloadFacts{TransferVerified: true, StreamComplete: true, MediaValid: true, Authorized: true, Kind: "video", MIME: "video/mp4", Extension: ".mp4", WrittenBytes: resources.MaxBytes + 1, ReadBytes: resources.MaxBytes + 1, WrittenSHA256: digest(syntheticVideo), ReadSHA256: digest(syntheticVideo)}}
	if _, e = expectedResource(r); e == nil {
		t.Fatal("oversize receipt bypassed source/library limit")
	}
}
