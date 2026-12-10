package videoresult

import (
	"bytes"
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestNewNamesFollowSourceMIMESubtypeNotExtension(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	var calls atomic.Int32
	base := fakeDownload(&calls, syntheticVideo, nil)
	s.download = func(ctx context.Context, url string, w io.Writer, auth func(context.Context) error) (downloadFacts, error) {
		d, e := base(ctx, url, w, auth)
		d.MIME = "video/quicktime"
		d.Extension = ".mov"
		return d, e
	}
	got, e := s.Materialize(context.Background(), id, appID, "https://result.example/movie", allow, observed)
	if e != nil || got.Name != "generated.quicktime" {
		t.Fatal("Source default name mismatch", e)
	}
	r, _, e := s.load(id, appID)
	if e != nil || r.NamePolicy != "source_mime_subtype_v1" || r.Token != id+".media" || got.ID != ResourceID(id) {
		t.Fatal("name policy absent or identity changed")
	}
}
func legacyNameRecord(t *testing.T, s *Stager, id, phase string) record {
	t.Helper()
	var calls atomic.Int32
	var body bytes.Buffer
	d, e := fakeDownload(&calls, syntheticVideo, nil)(context.Background(), "https://result.example/old", &body, allow)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(s.path, id+".media"), body.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	return record{Version: 1, RootID: s.marker.ID, TaskID: id, ApplicationID: appID, ResourceID: ResourceID(id), URLSHA256: digest([]byte(d.URL)), Token: id + ".media", Phase: phase, Download: &d}
}
func TestLegacyConfirmedNameIsExactAndNeverRepublished(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	r := legacyNameRecord(t, s, id, "published")
	prior, e := library.Put(context.Background(), bytes.NewReader(syntheticVideo), "已有回执名称.mov", "video/mp4", appID, ResourceID(id))
	if e != nil {
		t.Fatal(e)
	}
	r.Resource = &prior
	if _, e = s.save(context.Background(), r, nil); e != nil {
		t.Fatal(e)
	}
	wrapper := &wrappedResources{Resources: library}
	wrapper.put = func(context.Context, io.Reader, string, string, string, string) (protocol.Resource, error) {
		t.Fatal("renaming triggered another Put")
		return protocol.Resource{}, nil
	}
	s.resources = wrapper
	got, e := s.Recover(context.Background(), id, appID, allow, observed)
	if e != nil || got != prior || wrapper.puts.Load() != 0 {
		t.Fatal("legacy exact receipt changed", e)
	}
}
func TestLegacyStartedUnknownKeepsOriginalNamePolicyWithoutPut(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	r := legacyNameRecord(t, s, id, "publication_started")
	if _, e := s.save(context.Background(), r, nil); e != nil {
		t.Fatal(e)
	}
	wrapper := &wrappedResources{Resources: library}
	wrapper.put = func(context.Context, io.Reader, string, string, string, string) (protocol.Resource, error) {
		t.Fatal("unknown Put was repeated for rename")
		return protocol.Resource{}, nil
	}
	s.resources = wrapper
	if _, e := s.Recover(context.Background(), id, appID, allow, observed); e == nil {
		t.Fatal("missing old acknowledgement declared success")
	}
	prior, e := library.Put(context.Background(), bytes.NewReader(syntheticVideo), "video-"+id+".mp4", "video/mp4", appID, ResourceID(id))
	if e != nil {
		t.Fatal(e)
	}
	got, e := s.Recover(context.Background(), id, appID, allow, observed)
	if e != nil || got != prior || wrapper.puts.Load() != 0 {
		t.Fatal("late old acknowledgement not matched exactly", e)
	}
}
