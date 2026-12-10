package mediarender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type engineFunc func(context.Context, io.ReaderAt, int64, int) (Image, error)

func (f engineFunc) Thumbnail(c context.Context, r io.ReaderAt, n int64, s int) (Image, error) {
	return f(c, r, n, s)
}
func source(t *testing.T, data []byte) Source {
	t.Helper()
	p := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return Source{File: f, Owner: "owner", AssetID: "asset", Revision: 1, Kind: "image", MIME: "image/png", ByteSize: int64(len(data)), Revalidate: func(context.Context) error { return nil }}
}
func fakeImage(ctx context.Context, r io.ReaderAt, n int64, size int) (Image, error) {
	raw, err := io.ReadAll(io.NewSectionReader(r, 0, n))
	return Image{Content: []byte("RIFF0000WEBPvalid"), SHA256: fmt.Sprintf("%x", sha256.Sum256(raw)), Width: size, Height: size / 2}, err
}
func code(t *testing.T, err error, want string) {
	t.Helper()
	var f *fault.Error
	if !errors.As(err, &f) || f.Code != want {
		t.Fatalf("want %s got %v", want, err)
	}
}
func TestVariantsAndRequiredSource(t *testing.T) {
	for _, size := range []int{128, 320, 640, 1280} {
		if err := (Variant{size, 1}).Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []Variant{{0, 1}, {256, 1}, {128, 0}, {128, 2}} {
		if v.Validate() == nil {
			t.Fatal("invalid variant accepted")
		}
	}
	s := source(t, []byte("raw"))
	s.Revalidate = nil
	_, err := New(engineFunc(fakeImage)).Thumbnail(context.Background(), s, Variant{128, 1})
	code(t, err, "media_source_required")
	s.Revalidate = func(context.Context) error { return nil }
	s.MIME = "application/octet-stream"
	_, err = New(engineFunc(fakeImage)).Thumbnail(context.Background(), s, Variant{128, 1})
	code(t, err, "thumbnail_unsupported")
}
func TestCacheAlwaysChecksOriginalAndAuthorityPreservesOffset(t *testing.T) {
	s := source(t, []byte("raw-original"))
	var calls, checks atomic.Int32
	r := New(engineFunc(func(ctx context.Context, f io.ReaderAt, n int64, size int) (Image, error) {
		calls.Add(1)
		return fakeImage(ctx, f, n, size)
	}))
	s.Revalidate = func(context.Context) error { checks.Add(1); return nil }
	s.File.Seek(3, io.SeekStart)
	first, err := r.Thumbnail(context.Background(), s, Variant{128, 1})
	if err != nil {
		t.Fatal(err)
	}
	first.Content[0] = 'x'
	second, err := r.Thumbnail(context.Background(), s, Variant{128, 1})
	if err != nil || second.Content[0] != 'R' || calls.Load() != 1 || checks.Load() != 4 {
		t.Fatal("cache or revalidation", err, calls.Load(), checks.Load())
	}
	offset, _ := s.File.Seek(0, io.SeekCurrent)
	if offset != 3 {
		t.Fatal("borrowed offset changed")
	}
	denied := errors.New("withdrawn")
	s.Revalidate = func(context.Context) error { return denied }
	if _, err := r.Thumbnail(context.Background(), s, Variant{128, 1}); !errors.Is(err, denied) {
		t.Fatal("cached access bypassed", err)
	}
	s.Revalidate = func(context.Context) error { return nil }
	if err := os.WriteFile(s.File.Name(), []byte("new-original"), 0600); err != nil {
		t.Fatal(err)
	}
	third, err := r.Thumbnail(context.Background(), s, Variant{128, 1})
	if err != nil || third.CacheKey == second.CacheKey || calls.Load() != 2 {
		t.Fatal("full SHA not cache key", err)
	}
	for _, change := range []func(*Source){func(s *Source) { s.Owner = "other" }, func(s *Source) { s.AssetID = "other" }, func(s *Source) { s.Revision++ }} {
		copy := s
		change(&copy)
		if _, err := r.Thumbnail(context.Background(), copy, Variant{128, 1}); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 5 {
		t.Fatal("cross scope cache alias")
	}
}
func TestLateRevocationAndChangedSameSizeOriginalDoNotCache(t *testing.T) {
	for _, mutation := range []bool{false, true} {
		t.Run(fmt.Sprint(mutation), func(t *testing.T) {
			s := source(t, []byte("input"))
			before, _ := s.File.Stat()
			var checks, calls int
			denied := errors.New("late revoke")
			s.Revalidate = func(context.Context) error {
				checks++
				if !mutation && checks == 2 {
					return denied
				}
				return nil
			}
			r := New(engineFunc(func(ctx context.Context, f io.ReaderAt, n int64, size int) (Image, error) {
				calls++
				out, err := fakeImage(ctx, f, n, size)
				if mutation {
					os.WriteFile(s.File.Name(), []byte("other"), 0600)
					os.Chtimes(s.File.Name(), before.ModTime(), before.ModTime())
				}
				return out, err
			}))
			_, err := r.Thumbnail(context.Background(), s, Variant{128, 1})
			if mutation {
				code(t, err, "asset_integrity")
			} else if !errors.Is(err, denied) {
				t.Fatal(err)
			}
			if len(r.cache) != 0 {
				t.Fatal("failed result cached")
			}
			if calls != 1 {
				t.Fatal(calls)
			}
		})
	}
}
func TestSVGIsSanitizedWithoutEngineOriginalUnchanged(t *testing.T) {
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10"><rect width="20" height="10" fill="red"/></svg>`)
	s := source(t, raw)
	s.MIME = "image/svg+xml"
	r := New(nil)
	out, err := r.Thumbnail(context.Background(), s, Variant{128, 1})
	if err != nil || out.MIME != "image/svg+xml" || !bytes.Contains(out.Content, []byte("<svg")) {
		t.Fatal(err)
	}
	actual, _ := os.ReadFile(s.File.Name())
	if !bytes.Equal(actual, raw) {
		t.Fatal("original transformed")
	}
	bad := source(t, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	bad.MIME = s.MIME
	_, err = r.Thumbnail(context.Background(), bad, Variant{128, 1})
	code(t, err, "invalid_svg")
}
func TestWrongEngineSHAAndCancelledAdmissionRejected(t *testing.T) {
	s := source(t, []byte("raw"))
	r := New(engineFunc(func(ctx context.Context, f io.ReaderAt, n int64, size int) (Image, error) {
		out, err := fakeImage(ctx, f, n, size)
		out.SHA256 = strings.Repeat("0", 64)
		return out, err
	}))
	_, err := r.Thumbnail(context.Background(), s, Variant{128, 1})
	code(t, err, "media_engine_invalid")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = r.Thumbnail(ctx, s, Variant{128, 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestConcurrencyIsBoundedAndCacheBytesAreBounded(t *testing.T) {
	var active, maximum atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{}, 8)
	r := New(engineFunc(func(ctx context.Context, f io.ReaderAt, n int64, size int) (Image, error) {
		a := active.Add(1)
		for old := maximum.Load(); a > old && !maximum.CompareAndSwap(old, a); old = maximum.Load() {
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		active.Add(-1)
		return fakeImage(ctx, f, n, size)
	}))
	s := source(t, []byte("original"))
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			copy := s
			copy.AssetID = fmt.Sprint(i)
			_, err := r.Thumbnail(context.Background(), copy, Variant{128, 1})
			errs <- err
		}(i)
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("did not start")
		}
	}
	if maximum.Load() != 2 {
		t.Fatal(maximum.Load())
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if maximum.Load() > 2 {
		t.Fatal(maximum.Load())
	}
	large := Result{Content: bytes.Repeat([]byte{1}, 16<<20)}
	for i := range 4 {
		r.remember(fmt.Sprint(i), large)
	}
	if r.size > CacheBytes || len(r.cache) != 2 {
		t.Fatal(r.size, len(r.cache))
	}
}
func TestActualPillowMatchesSourceRasterBytes(t *testing.T) {
	python, script := os.Getenv("FPL_TEST_MEDIA_ENGINE_PYTHON"), os.Getenv("FPL_TEST_MEDIA_ENGINE_SCRIPT")
	if python == "" || script == "" {
		t.Skip("explicit isolated Pillow interpreter and shared media script required")
	}
	raw, err := os.ReadFile("testdata/raster.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Pillow  string `json:"pillow"`
		Vectors []struct {
			Case     string `json:"case"`
			Size     int    `json:"size"`
			Original []byte `json:"original"`
			Width    int    `json:"width"`
			Height   int    `json:"height"`
			SHA256   string `json:"sha256"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Vectors) != 16 {
		t.Fatal("missing Source cases")
	}
	r := New(PythonEngine{python, script})
	for _, v := range fixture.Vectors {
		t.Run(fmt.Sprintf("%s-%d", v.Case, v.Size), func(t *testing.T) {
			s := source(t, v.Original)
			if bytes.HasPrefix(v.Original, []byte{0xff, 0xd8}) {
				s.MIME = "image/jpeg"
			} else if bytes.HasPrefix(v.Original, []byte("GIF")) {
				s.MIME = "image/gif"
			}
			out, err := r.Thumbnail(context.Background(), s, Variant{v.Size, 1})
			if err != nil {
				t.Fatal(err)
			}
			if out.Width != v.Width || out.Height != v.Height || fmt.Sprintf("%x", sha256.Sum256(out.Content)) != v.SHA256 {
				t.Fatal("Source raster byte/EXIF/alpha/size drift")
			}
		})
	}
	s := source(t, []byte("not a png"))
	_, err = r.Thumbnail(context.Background(), s, Variant{128, 1})
	code(t, err, "thumbnail_unsupported")
}

func TestUnavailableImageDeploymentIs503NotAnInvalidOriginal(t *testing.T) {
	s := source(t, []byte("raw"))
	r := New(PythonEngine{Python: filepath.Join(t.TempDir(), "missing-python"), Script: "/explicit/missing-script.py"})
	_, err := r.Thumbnail(context.Background(), s, Variant{128, 1})
	code(t, err, "media_engine_unavailable")
	var public *fault.Error
	if !errors.As(err, &public) || public.Status != 503 {
		t.Fatal(err)
	}
	python, script := os.Getenv("FPL_TEST_MEDIA_ENGINE_PYTHON"), os.Getenv("FPL_TEST_MEDIA_ENGINE_SCRIPT")
	if python == "" || script == "" {
		return
	}
	// A real interpreter with site-packages intentionally removed exercises the
	// worker's ImportError contract, rather than faking an HTTP status or stderr.
	wrapper := filepath.Join(t.TempDir(), "without_pillow.py")
	raw := fmt.Sprintf("import sys,runpy\nsys.path=[p for p in sys.path if 'site-packages' not in p]\nrunpy.run_path(%q,run_name='__main__')\n", script)
	if err := os.WriteFile(wrapper, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	r = New(PythonEngine{Python: python, Script: wrapper})
	_, err = r.Thumbnail(context.Background(), s, Variant{128, 1})
	code(t, err, "media_engine_unavailable")
	if !errors.As(err, &public) || public.Status != 503 {
		t.Fatal(err)
	}
}
