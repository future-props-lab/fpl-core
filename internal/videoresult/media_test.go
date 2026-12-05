package videoresult

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/google/uuid"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestGenericMediaUsesSamePublisherAndPersistentSourcePolicy(t *testing.T) {
	for _, v := range []struct {
		mime  string
		bytes []byte
	}{
		{"image/png", []byte("\x89PNG\r\n\x1a\nsynthetic-image")},
		{"image/jpeg", []byte("\xff\xd8\xffsynthetic-image")},
		{"audio/ogg", []byte("OggSsynthetic-audio")},
		{"video/mp4", syntheticVideo},
	} {
		t.Run(v.mime, func(t *testing.T) {
			s, library, _ := fixture(t)
			id := uuid.NewString()
			calls := 0
			s.downloadMedia = func(ctx context.Context, url string, w io.Writer, auth func(context.Context) error) (downloadFacts, error) {
				calls++
				kind, mime, ext := videoprovider.GeneratedMediaType(v.bytes, v.mime)
				n, e := w.Write(v.bytes)
				sum := digest(v.bytes[:n])
				return downloadFacts{Transport: "media_any", URL: url, ReadBytes: int64(n), WrittenBytes: int64(n), ReadSHA256: sum, WrittenSHA256: sum, StreamComplete: e == nil, MediaValid: true, Authorized: true, TransferVerified: e == nil, Kind: kind, MIME: mime, Extension: ext}, e
			}
			got, e := s.MaterializeMedia(context.Background(), id, appID, "https://result.example/media", allow, observed)
			if e != nil || got.MIMEType != v.mime || calls != 1 {
				t.Fatal("generic media not published", e)
			}
			r, _, e := s.load(id, appID)
			if e != nil || r.DownloadPolicy != "media_any" || r.Download.Transport != "media_any" {
				t.Fatal("download policy not persisted")
			}
			if _, e = s.Materialize(context.Background(), id, appID, "https://result.example/media", allow, observed); e == nil {
				t.Fatal("legacy video entry adopted generic policy")
			}
			s.Close()
			opened, e := Open(s.path, library)
			if e != nil {
				t.Fatal(e)
			}
			defer opened.Close()
			again, e := opened.Recover(context.Background(), id, appID, allow, observed)
			if e != nil || again != got {
				t.Fatal("generic receipt not recoverable", e)
			}
		})
	}
}
func TestGenericMediaCannotDowngradeMagicOrPolicy(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	body := []byte("not PNG even with a valid complete hash")
	s.downloadMedia = func(ctx context.Context, url string, w io.Writer, auth func(context.Context) error) (downloadFacts, error) {
		n, e := w.Write(body)
		sum := digest(body)
		return downloadFacts{Transport: "media_any", URL: url, ReadBytes: int64(n), WrittenBytes: int64(n), ReadSHA256: sum, WrittenSHA256: sum, StreamComplete: true, MediaValid: true, Authorized: true, TransferVerified: true, Kind: "image", MIME: "image/png", Extension: ".png"}, e
	}
	if _, e := s.MaterializeMedia(context.Background(), id, appID, "https://result.example/image", allow, observed); e == nil {
		t.Fatal("generic original bypassed magic")
	}
	r, _, e := s.load(id, appID)
	if e != nil {
		t.Fatal(e)
	}
	r.DownloadPolicy = ""
	raw, _ := json.Marshal(r)
	os.WriteFile(filepath.Join(s.path, id+".json"), raw, 0600)
	if _, e := s.Recover(context.Background(), id, appID, allow, observed); e == nil {
		t.Fatal("missing persistent policy accepted")
	}
}
