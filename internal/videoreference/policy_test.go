package videoreference

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
)

func TestSourcePureResponseAndEndpointVectors(t *testing.T) {
	raw, e := os.ReadFile("testdata/source_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Source  map[string]string `json:"source_sha256"`
		Results []struct {
			Value, Endpoint, Result string
			Valid                   bool
		} `json:"result_vectors"`
		Tempfile []struct {
			Body, Result string
			Valid        bool
		} `json:"tempfile_vectors"`
		Endpoints []struct {
			Value, Result string
			Valid         bool
		} `json:"endpoint_vectors"`
		Names []struct{ Extension, Result string } `json:"filename_vectors"`
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	if len(fixture.Results)+len(fixture.Tempfile)+len(fixture.Endpoints)+len(fixture.Names) != 62 {
		t.Fatal("missing source vectors")
	}
	for name, want := range fixture.Source {
		raw, e := os.ReadFile(filepath.Join("../..", name))
		if e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != want {
			t.Fatal("source temporary-upload contract changed; review and regenerate")
		}
	}
	for _, v := range fixture.Results {
		got, e := validateResult(v.Value, v.Endpoint)
		if (e == nil) != v.Valid || v.Valid && got != v.Result {
			t.Errorf("source result policy mismatch for synthetic %q", v.Value)
		}
	}
	for _, v := range fixture.Tempfile {
		got, e := responseURL([]byte(v.Body), TempfileEndpoint)
		if (e == nil) != v.Valid || v.Valid && got != v.Result {
			t.Errorf("source tempfile shape mismatch for %q", v.Body)
		}
	}
	for _, v := range fixture.Endpoints {
		got, e := normalizeEndpoint(v.Value)
		if (e == nil) != v.Valid || v.Valid && got != v.Result {
			t.Errorf("source endpoint policy mismatch for %q", v.Value)
		}
	}
	for _, v := range fixture.Names {
		if !strings.HasSuffix(v.Result, v.Extension) || len(v.Result) != 32+len(v.Extension) || strings.Contains(v.Result, "original") {
			t.Fatal("source opaque filename convention changed")
		}
	}
}
func TestRedirectResponsesAreNotFollowedAndHTTPFailuresNeverRetry(t *testing.T) {
	for _, status := range []int{200, 300, 302, 307, 399, 400, 429, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				if r.URL.Path != "/upload" {
					t.Error("redirect followed")
				}
				w.Header().Set("Location", "/must-not-follow")
				w.WriteHeader(status)
				fmt.Fprint(w, "https://"+r.Host+"/accepted-reference")
			}))
			defer server.Close()
			u := newUploader(t, server.URL+"/upload", NewTransport())
			var records []uploadFacts
			got, e := u.Upload(context.Background(), slot(), []byte("data"), "image/png", allow, observeList(t, &records))
			if status < 400 {
				if e != nil || got == "" {
					t.Fatalf("source accepts body without following redirect: %v", e)
				}
			} else {
				assertError(t, e, "upload_http_unconfirmed")
				if got != "" {
					t.Fatal("error HTTP response adopted URL")
				}
			}
			if calls.Load() != 1 {
				t.Fatal("POST retried or redirected")
			}
		})
	}
}
func TestResponseBoundariesAndCompression(t *testing.T) {
	for _, kind := range []string{"exact", "oversize", "invalid-utf8", "generic-json", "wrong-host", "gzip", "gzip-oversize"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				prefix := "https://" + r.Host + "/"
				body := []byte(prefix + "reference")
				switch kind {
				case "exact":
					body = []byte(prefix + strings.Repeat("a", MaxResponseBytes-len(prefix)))
				case "oversize", "gzip-oversize":
					body = []byte(prefix + strings.Repeat("a", MaxResponseBytes+1-len(prefix)))
				case "invalid-utf8":
					body = append(body, 0xff)
				case "generic-json":
					body = []byte(`{"url":"` + prefix + `reference"}`)
				case "wrong-host":
					body = []byte("https://another.example/reference")
				}
				if strings.HasPrefix(kind, "gzip") {
					w.Header().Set("Content-Encoding", "gzip")
					gz := gzip.NewWriter(w)
					gz.Write(body)
					gz.Close()
				} else {
					w.Write(body)
				}
			}))
			defer server.Close()
			u := newUploader(t, server.URL+"/upload", NewTransport())
			var records []uploadFacts
			got, e := u.Upload(context.Background(), slot(), []byte("data"), "image/png", allow, observeList(t, &records))
			if kind == "exact" || kind == "gzip" {
				if e != nil || got == "" || !records[len(records)-1].Confirmed {
					t.Fatal("valid response rejected")
				}
			} else if e == nil || got != "" || records[len(records)-1].Confirmed {
				t.Fatal("invalid response accepted")
			}
		})
	}
}
func TestExactTempfileEndpointDoesNotAdoptAliases(t *testing.T) {
	body := []byte(`{"success":true,"files":[{"id":"A1"}]}`)
	for _, endpoint := range []string{TempfileEndpoint + "?key=fixture", TempfileEndpoint + "#fragment", "https://tempfile.org/other", "https://www.tempfile.org/api/upload/local"} {
		if _, e := responseURL(body, endpoint); e == nil {
			t.Fatal("unrecognized endpoint gained special JSON contract")
		}
		reader, _, _, e := multipartBody(endpoint, "opaque.png", "image/png", []byte("data"))
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := io.ReadAll(reader)
		if !bytes.Contains(raw, []byte(`name="file"`)) || bytes.Contains(raw, []byte("expiryHours")) {
			t.Fatal("generic endpoint aliased to tempfile API")
		}
	}
}
func TestAuthorizationEndpointAndReferenceFailuresNeverIssue(t *testing.T) {
	blockedTransport := roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("blocked input issued request"); return nil, nil })
	for _, endpoint := range []string{"", "http://remote.example/upload", "https://user:secret@host/upload", "file:///tmp/upload"} {
		u := newUploader(t, endpoint, blockedTransport)
		_, e := u.Upload(context.Background(), slot(), []byte("data"), "image/png", allow, func(taskstore.ModelObservation) error { return nil })
		if e == nil {
			t.Fatal("unsafe/unconfigured endpoint accepted")
		}
	}
	u := newUploader(t, "https://upload.example/upload", blockedTransport)
	_, e := u.Upload(context.Background(), slot(), []byte("data"), "image/png", func(context.Context) error { return fmt.Errorf("private-key") }, func(taskstore.ModelObservation) error { return nil })
	assertError(t, e, "authorization_revoked")
	for _, tc := range []struct {
		slot videoprovider.ReferenceSlot
		mime string
		size int
		ok   bool
	}{{slot(), "image/png", 30 << 20, true}, {slot(), "image/png", 30<<20 + 1, false}, {slot(), "image/gif", 1, false}, {videoprovider.ReferenceSlot{ID: "video", Kind: "video"}, "video/mp4", 45 << 20, true}, {videoprovider.ReferenceSlot{ID: "video", Kind: "video"}, "video/mp4", 45<<20 + 1, false}, {videoprovider.ReferenceSlot{ID: "audio", Kind: "audio"}, "audio/wav", 1, false}, {videoprovider.ReferenceSlot{ID: "image", Kind: "image", Role: "first_frame"}, "image/png", 1, false}} {
		_, ok := referenceType(tc.slot, tc.mime, tc.size)
		if ok != tc.ok {
			t.Fatal("source reference bound/type differs")
		}
	}
}
func TestConcurrentUploadsRetainIndependentBindings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, "https://"+r.Host+"/reference")
	}))
	defer server.Close()
	u := newUploader(t, server.URL+"/upload", NewTransport())
	var wg sync.WaitGroup
	names := sync.Map{}
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var records []uploadFacts
			ref := slot()
			ref.ID = fmt.Sprint("ref-", i)
			_, e := u.Upload(context.Background(), ref, []byte(fmt.Sprint(i)), "image/png", allow, observeList(t, &records))
			if e != nil {
				t.Error(e)
				return
			}
			last := records[len(records)-1]
			if last.Reference.ID != ref.ID {
				t.Error("mixed reference binding")
			}
			if _, dup := names.LoadOrStore(last.UploadName, true); dup {
				t.Error("opaque name reused")
			}
		}(i)
	}
	wg.Wait()
}
func TestConfiguredReadsLiveSettingWithoutNetworkOrReference(t *testing.T) {
	var endpoint atomic.Value
	endpoint.Store("")
	var resolves atomic.Int32
	u, e := New(func(context.Context) (string, error) { resolves.Add(1); return endpoint.Load().(string), nil }, roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("pre-admission config check performed network")
		return nil, nil
	}))
	if e != nil {
		t.Fatal(e)
	}
	assertError(t, u.Configured(context.Background()), "endpoint_unconfigured")
	endpoint.Store("https://192.168.1.2/upload")
	if e = u.Configured(context.Background()); e != nil {
		t.Fatal("valid changed Source setting not observed")
	}
	endpoint.Store("http://remote.example/upload")
	assertError(t, u.Configured(context.Background()), "invalid_endpoint")
	endpoint.Store("http://localhost:9999/upload")
	if e = u.Configured(context.Background()); e != nil {
		t.Fatal("loopback Source setting not observed")
	}
	if resolves.Load() != 4 {
		t.Fatal("configuration cached across changes")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assertError(t, u.Configured(ctx), "upload_cancelled")
	if resolves.Load() != 4 {
		t.Fatal("cancelled configuration lookup continued")
	}
}
