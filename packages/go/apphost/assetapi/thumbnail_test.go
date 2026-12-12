package assetapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type thumbnailAuthority struct {
	revoked  bool
	checks   int
	revokeAt int
}

func (*thumbnailAuthority) ApplicationID() string { return "dsh-presentation-workshop" }
func (a *thumbnailAuthority) Exchange(context.Context, string) (client.Credentials, error) {
	return client.Credentials{Token: "synthetic-thumbnail-session", Account: protocol.Account{ID: "owner", Role: "user", Active: true}}, nil
}
func (a *thumbnailAuthority) Introspect(context.Context, string) (client.Session, error) {
	a.checks++
	if a.revoked || a.revokeAt == a.checks {
		return client.Session{}, &client.Error{Status: 401, Code: "unauthorized", Detail: "synthetic revocation"}
	}
	return client.Session{Account: protocol.Account{ID: "owner", Role: "user", Active: true}, ID: "browser-session", Expires: time.Now().Add(time.Hour).Unix()}, nil
}
func (a *thumbnailAuthority) Revoke(context.Context, string) error { a.revoked = true; return nil }

type thumbnailEngineHook struct {
	engine mediarender.ImageEngine
	after  func()
}

func (e thumbnailEngineHook) Thumbnail(ctx context.Context, r io.ReaderAt, n int64, size int) (mediarender.Image, error) {
	image, err := e.engine.Thumbnail(ctx, r, n, size)
	if e.after != nil {
		e.after()
	}
	return image, err
}

type thumbnailHarness struct {
	handler   http.Handler
	cookies   []*http.Cookie
	files     *assets.Store
	dbPath    string
	authority *thumbnailAuthority
}

func (h thumbnailHarness) call(method, path, etag string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:9362"+path, nil)
	r.Header.Set("Origin", "http://127.0.0.1:9362")
	if etag != "" {
		r.Header.Set("If-None-Match", etag)
	}
	for _, c := range h.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, r)
	return w
}
func thumbnailFixture(t *testing.T, renderer *mediarender.Renderer) thumbnailHarness {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(root, "assets.db")
	db, err := sqlite.Create(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Apply(context.Background(), db, "assets", assets.Migrations()); err != nil {
		t.Fatal(err)
	}
	files, err := assets.New(context.Background(), db, root)
	if err != nil {
		t.Fatal(err)
	}
	authority := &thumbnailAuthority{}
	host, err := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9362", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: bytes.Repeat([]byte("s"), 32)})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(Content{Store: files, Renderer: renderer}).Install(mux)
	h := thumbnailHarness{handler: host.Handler(mux), files: files, dbPath: dbPath, authority: authority}
	login := httptest.NewRequest("POST", "http://127.0.0.1:9362/v1/app/login", strings.NewReader(`{}`))
	login.Header.Set("Origin", "http://127.0.0.1:9362")
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, login)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	state := w.Result().Cookies()[0]
	exchange := httptest.NewRequest("POST", "http://127.0.0.1:9362/v1/app/session", strings.NewReader(`{"ticket":"code","state":"`+state.Value+`"}`))
	exchange.Header.Set("Origin", "http://127.0.0.1:9362")
	exchange.AddCookie(state)
	w = httptest.NewRecorder()
	h.handler.ServeHTTP(w, exchange)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	h.cookies = w.Result().Cookies()
	return h
}
func mediaEngine(t *testing.T) mediarender.PythonEngine {
	t.Helper()
	python, script := os.Getenv("FPL_TEST_MEDIA_ENGINE_PYTHON"), os.Getenv("FPL_TEST_MEDIA_ENGINE_SCRIPT")
	if python == "" || script == "" {
		t.Skip("explicit isolated media engine required")
	}
	return mediarender.PythonEngine{Python: python, Script: script}
}

type thumbnailVector struct {
	Case                string `json:"case"`
	Size, Width, Height int
	Original            []byte
	SHA256              string `json:"sha256"`
}

func thumbnailVectors(t *testing.T) []thumbnailVector {
	t.Helper()
	raw, err := os.ReadFile("../mediarender/testdata/raster.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Vectors []thumbnailVector }
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture.Vectors
}
func uploadThumbnail(t *testing.T, h thumbnailHarness, id string, data []byte, mime, name, owner string) assets.File {
	t.Helper()
	file, err := h.files.UploadLibrary(context.Background(), owner, assets.Upload{RequestID: id, Filename: name, MIME: mime, Data: data, MaxBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return file
}
func TestThumbnailVariantMatchesBoundedSourceQueryContract(t *testing.T) {
	for _, text := range []string{"128", "320", "640", "1280", "000320", "１２８", "١٢٨"} {
		if _, err := ThumbnailSize(url.Values{"size": {text}}); err != nil {
			t.Fatal(text, err)
		}
	}
	for _, text := range []string{"", "+320", " 320", "320.0", "256", "-128", "true"} {
		if _, err := ThumbnailSize(url.Values{"size": {text}}); err == nil {
			t.Fatal("invalid size accepted", text)
		}
	}
	if v, err := ThumbnailVariant(url.Values{}); err != nil || v != (mediarender.Variant{Size: 320, Page: 1}) {
		t.Fatal(v, err)
	}
	for _, page := range []string{"0", "-1", "2", "wrong"} {
		if _, err := ThumbnailVariant(url.Values{"page": {page}}); err == nil {
			t.Fatal("invalid page accepted", page)
		}
	}
	if v, err := ThumbnailVariant(url.Values{"size": {"128", "640"}, "page": {"1.0"}}); err != nil || v.Size != 640 || v.Page != 1 {
		t.Fatal("Source last scalar value / lax page changed", v, err)
	}
}
func TestActualThumbnailHTTPMatchesSourcePillowAndFreshHeadConditionalCache(t *testing.T) {
	renderer := mediarender.New(mediaEngine(t))
	h := thumbnailFixture(t, renderer)
	for i, v := range thumbnailVectors(t) {
		mime, name := "image/png", "source.png"
		if bytes.HasPrefix(v.Original, []byte{255, 216}) {
			mime, name = "image/jpeg", "source.jpg"
		}
		if bytes.HasPrefix(v.Original, []byte("GIF")) {
			mime, name = "image/gif", "source.gif"
		}
		file := uploadThumbnail(t, h, fmtID(i), v.Original, mime, name, "owner")
		path := "/v1/files/" + file.ID + "/thumbnail?size=" + fmtIDNumber(v.Size)
		w := h.call("GET", path, "")
		sum := sha256.Sum256(w.Body.Bytes())
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" || hex.EncodeToString(sum[:]) != v.SHA256 {
			t.Fatal(v.Case, v.Size, w.Code, "derived bytes do not match actual Source renderer")
		}
		pixels := decodeThumbnailPixels(t, w.Body.Bytes())
		if pixels.Width != v.Width || pixels.Height != v.Height {
			t.Fatal("actual WebP decoded dimensions", v.Case, pixels)
		}
		if v.Case == "wide-alpha" {
			source := decodeThumbnailPixels(t, v.Original)
			if source.Alpha[1] >= 255 || pixels.Alpha != source.Alpha {
				t.Fatal("transparent PNG alpha lost", source, pixels)
			}
		}
		if v.Case == "animated-first" {
			source := decodeThumbnailPixels(t, v.Original)
			for channel := 0; channel < 4; channel++ {
				delta := pixels.Pixel[channel] - source.Pixel[channel]
				if delta < -6 || delta > 6 {
					t.Fatal("animation first frame pixels changed", source, pixels)
				}
			}
		}
		etag := w.Header().Get("ETag")
		checks := h.authority.checks
		head := h.call("HEAD", path, "")
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != etag || h.authority.checks <= checks {
			t.Fatal("HEAD bypassed fresh authorization")
		}
		checks = h.authority.checks
		cached := h.call("GET", path, etag)
		if cached.Code != 304 || cached.Body.Len() != 0 || h.authority.checks <= checks {
			t.Fatal("conditional cache bypassed fresh authorization", cached.Code)
		}
		original, _, err := h.files.Content(context.Background(), "owner", file.ID)
		if err != nil {
			t.Fatal(err)
		}
		actual, _ := io.ReadAll(original)
		original.Close()
		if !bytes.Equal(actual, v.Original) {
			t.Fatal("thumbnail rewrote original")
		}
	}
}
func fmtID(i int) string       { return "source-vector-" + fmtIDNumber(i) }
func fmtIDNumber(i int) string { var b [24]byte; return string(strconv.AppendInt(b[:0], int64(i), 10)) }
func TestThumbnailMissingEngineForeignScopeAndRevokedConditionalNeverReturnImage(t *testing.T) {
	h := thumbnailFixture(t, nil)
	v := thumbnailVectors(t)[0]
	file := uploadThumbnail(t, h, "missing-engine", v.Original, "image/png", "source.png", "owner")
	for _, query := range []string{"size=256", "size=128&page=0", "size=128&page=2", "size=bad"} {
		w := h.call("GET", "/v1/files/"+file.ID+"/thumbnail?"+query, "")
		if w.Code != 422 {
			t.Fatal(query, w.Code)
		}
	}
	if w := h.call("GET", "/v1/files/"+file.ID+"/thumbnail", ""); w.Code != 503 {
		t.Fatal("missing renderer did not fail explicitly", w.Code, w.Body.String())
	}
	foreign := uploadThumbnail(t, h, "other-owner", v.Original, "image/png", "other.png", "other")
	if w := h.call("GET", "/v1/files/"+foreign.ID+"/thumbnail", ""); w.Code != 404 {
		t.Fatal("foreign owner read", w.Code)
	}
	h.authority.revoked = true
	if w := h.call("GET", "/v1/files/"+file.ID+"/thumbnail", `"stale-cache"`); w.Code != 401 || w.Header().Get("Content-Type") == "image/webp" {
		t.Fatal("revoked conditional request returned image", w.Code)
	}
}
func TestActualThumbnailLateRevocationAndCanonicalPathSwapReturnNoDerivative(t *testing.T) {
	for _, change := range []string{"revoke", "path"} {
		t.Run(change, func(t *testing.T) {
			engine := mediaEngine(t)
			var h thumbnailHarness
			var file assets.File
			hooked := thumbnailEngineHook{engine: engine, after: func() {
				if change == "revoke" {
					h.authority.revoked = true
					return
				}
				original, _, err := h.files.Content(context.Background(), "owner", file.ID)
				if err != nil {
					t.Fatal(err)
				}
				path := original.Name()
				raw, _ := io.ReadAll(original)
				original.Close()
				if err := os.Rename(path, path+".previous"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}}
			h = thumbnailFixture(t, mediarender.New(hooked))
			v := thumbnailVectors(t)[0]
			file = uploadThumbnail(t, h, "racing", v.Original, "image/png", "source.png", "owner")
			w := h.call("GET", "/v1/files/"+file.ID+"/thumbnail?size=128", "")
			if w.Code == 200 || w.Code == 304 || w.Header().Get("Content-Type") == "image/webp" {
				t.Fatal("changed source returned derivative", change, w.Code)
			}
		})
	}
}

type thumbnailPixels struct {
	Width, Height int
	Alpha         [2]int
	Pixel         [4]int
}

func decodeThumbnailPixels(t *testing.T, data []byte) thumbnailPixels {
	t.Helper()
	engine := mediaEngine(t)
	path := filepath.Join(t.TempDir(), "actual.webp")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	script := `from PIL import Image
import json,sys
with Image.open(sys.argv[1]) as original:
 im=original.convert("RGBA")
 print(json.dumps({"Width":im.width,"Height":im.height,"Alpha":im.getchannel("A").getextrema(),"Pixel":im.getpixel((im.width//2,im.height//2))}))`
	result, err := process.Run(context.Background(), process.Options{Executable: engine.Python, Args: []string{"-I", "-B", "-c", script, path}, MaxStdout: 4096, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal("independent WebP decode", err)
	}
	var pixels thumbnailPixels
	if json.Unmarshal(result.Output, &pixels) != nil {
		t.Fatal("invalid WebP pixel evidence")
	}
	return pixels
}
