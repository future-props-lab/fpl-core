package videoreference

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func allow(context.Context) error                                     { return nil }
func slot() videoprovider.ReferenceSlot {
	return videoprovider.ReferenceSlot{ID: "private-original-resource", Kind: "image"}
}
func observeList(t *testing.T, records *[]uploadFacts) func(taskstore.ModelObservation) error {
	return func(o taskstore.ModelObservation) error {
		t.Helper()
		if len(o.Partial) != 0 || o.Problem != nil || o.Interrupted {
			t.Error("upload fabricated public task state")
		}
		var envelope struct {
			TemporaryReference uploadFacts `json:"temporary_reference"`
		}
		if e := json.Unmarshal(o.Private, &envelope); e != nil {
			t.Fatal(e)
		}
		*records = append(*records, envelope.TemporaryReference)
		return nil
	}
}
func newUploader(t *testing.T, endpoint string, transport http.RoundTripper) *Uploader {
	t.Helper()
	u, e := New(func(context.Context) (string, error) { return endpoint, nil }, transport)
	if e != nil {
		t.Fatal(e)
	}
	return u
}
func assertError(t *testing.T, e error, code string) {
	t.Helper()
	var p *Error
	if !errors.As(e, &p) || p.Code != code {
		t.Fatalf("unexpected safe error: %v", e)
	}
}
func TestGenericUploadRealHTTPPrivateObservationAndFrozenBytes(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	original := []byte("synthetic-image")
	expected := bytes.Clone(original)
	var calls atomic.Int32
	var uploadedName string
	var returned string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/upload" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("wrong generic request contract")
		}
		if e := r.ParseMultipartForm(1024); e != nil {
			t.Error(e)
			return
		}
		defer r.MultipartForm.RemoveAll()
		file, header, e := r.FormFile("file")
		if e != nil {
			t.Error(e)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		uploadedName = header.Filename
		if !bytes.Equal(data, expected) || header.Header.Get("Content-Type") != "image/png" || !regexp.MustCompile(`^[0-9a-f]{32}\.png$`).MatchString(uploadedName) || r.FormValue("expiryHours") != "" {
			t.Error("reference bytes/name/field contract differs")
		}
		returned = "https://" + r.Host + "/private-reference?token=fixture"
		fmt.Fprint(w, " \n"+returned+"\n")
	}))
	defer server.Close()
	u := newUploader(t, server.URL+"/upload", NewTransport())
	var facts []uploadFacts
	capture := observeList(t, &facts)
	observe := func(o taskstore.ModelObservation) error {
		e := capture(o)
		if len(facts) == 1 {
			copy(original, []byte("mutated-by-caller"))
		}
		return e
	}
	result, e := u.Upload(context.Background(), slot(), original, "image/png", allow, observe)
	if e != nil || result != returned || calls.Load() != 1 {
		t.Fatalf("single upload failed: %v", e)
	}
	if len(facts) != 3 || facts[0].Stage != "prepared" || facts[1].Stage != "upload_started" || facts[2].Stage != "observed" || !facts[2].Confirmed || !facts[2].ResponseComplete || !facts[2].Attempted || facts[2].SHA256 != hashBytes(expected) || facts[2].Bytes != int64(len(expected)) || facts[2].UploadName != uploadedName {
		t.Fatal("missing exact private upload facts")
	}
	if strings.Contains(fmt.Sprintf("%#v", u), "127.0.0.1") {
		t.Fatal("uploader fmt leaked configuration")
	}
	if _, e = json.Marshal(u); e == nil {
		t.Fatal("uploader serialized private endpoint resolver")
	}
}
func TestExactTempfileFormAndJSONRealHTTP(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Host != "tempfile.org" || r.URL.Path != "/api/upload/local" {
			t.Error("wrong pinned provider contract")
		}
		if e := r.ParseMultipartForm(1024); e != nil {
			t.Error(e)
			return
		}
		defer r.MultipartForm.RemoveAll()
		f, h, e := r.FormFile("files")
		if e != nil {
			t.Error(e)
			return
		}
		f.Close()
		if r.FormValue("expiryHours") != "1" || !regexp.MustCompile(`^[0-9a-f]{32}\.mp4$`).MatchString(h.Filename) {
			t.Error("wrong tempfile fields/name")
		}
		fmt.Fprint(w, `{"success":true,"files":[{"id":"A1b2C3","name":"extra ignored"}]}`)
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	transport := roundTrip(func(r *http.Request) (*http.Response, error) {
		copy := r.Clone(r.Context())
		uri := *r.URL
		copy.URL = &uri
		copy.Host = r.URL.Host
		copy.URL.Scheme = target.Scheme
		copy.URL.Host = target.Host
		return server.Client().Transport.RoundTrip(copy)
	})
	u := newUploader(t, TempfileEndpoint, transport)
	var facts []uploadFacts
	result, e := u.Upload(context.Background(), videoprovider.ReferenceSlot{ID: "video-resource", Kind: "video"}, []byte("video"), "video/mp4", allow, observeList(t, &facts))
	if e != nil || result != "https://tempfile.org/A1b2C3/download" || calls.Load() != 1 || !facts[len(facts)-1].Confirmed {
		t.Fatalf("tempfile contract failed: %v", e)
	}
}
func TestConfiguredPrivateHTTPSIsNotResultDownloadPolicy(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, "https://"+r.Host+"/reference")
	}))
	defer server.Close()
	u := newUploader(t, server.URL+"/upload", server.Client().Transport)
	var facts []uploadFacts
	result, e := u.Upload(context.Background(), slot(), []byte("data"), "image/png", allow, observeList(t, &facts))
	if e != nil || result == "" {
		t.Fatalf("source-supported private HTTPS was rejected: %v", e)
	}
}
func TestLateRevocationAndObservationFailureKeepURLButStopContinuation(t *testing.T) {
	for _, boundary := range []string{"response", "observed", "observer-failure"} {
		t.Run(boundary, func(t *testing.T) {
			var revoked atomic.Bool
			var calls atomic.Int32
			var want string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				want = "https://" + r.Host + "/accepted-reference"
				if boundary == "response" {
					revoked.Store(true)
				}
				fmt.Fprint(w, want)
			}))
			defer server.Close()
			u := newUploader(t, server.URL+"/upload", NewTransport())
			var facts []uploadFacts
			capture := observeList(t, &facts)
			observe := func(o taskstore.ModelObservation) error {
				e := capture(o)
				if facts[len(facts)-1].Stage == "observed" {
					if boundary == "observed" {
						revoked.Store(true)
					}
					if boundary == "observer-failure" {
						return errors.New("private-storage-path")
					}
				}
				return e
			}
			auth := func(context.Context) error {
				if revoked.Load() {
					return errors.New("private-key")
				}
				return nil
			}
			got, e := u.Upload(context.Background(), slot(), []byte("data"), "image/png", auth, observe)
			code := "authorization_revoked"
			if boundary == "observer-failure" {
				code = "observation_unconfirmed"
			}
			assertError(t, e, code)
			last := facts[len(facts)-1]
			if got != want || last.ResultURL != want || !last.Confirmed || calls.Load() != 1 {
				t.Fatal("late error erased actual uploaded URL or retried")
			}
			if strings.Contains(e.Error(), "private-key") || strings.Contains(e.Error(), "storage-path") {
				t.Fatal("secret-bearing callback error leaked")
			}
		})
	}
}
func TestObserverFenceFailuresPreventPOST(t *testing.T) {
	for _, stage := range []string{"prepared", "upload_started"} {
		t.Run(stage, func(t *testing.T) {
			u := newUploader(t, "https://upload.example/api", roundTrip(func(*http.Request) (*http.Response, error) {
				t.Fatal("unconfirmed upload fence sent POST")
				return nil, nil
			}))
			var facts []uploadFacts
			capture := observeList(t, &facts)
			observe := func(o taskstore.ModelObservation) error {
				capture(o)
				if facts[len(facts)-1].Stage == stage {
					return errors.New("private-record")
				}
				return nil
			}
			got, e := u.Upload(context.Background(), slot(), []byte("data"), "image/png", allow, observe)
			assertError(t, e, "observation_unconfirmed")
			if got != "" {
				t.Fatal("unsent reference invented URL")
			}
		})
	}
}
func TestRealResponseDisconnectKeepsCandidateAndNeverRetries(t *testing.T) {
	var calls atomic.Int32
	var want string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		want = "https://" + r.Host + "/partial-candidate"
		w.Header().Set("Content-Length", fmt.Sprint(len(want)+100))
		fmt.Fprint(w, want)
	}))
	defer server.Close()
	u := newUploader(t, server.URL+"/upload", NewTransport())
	var facts []uploadFacts
	got, e := u.Upload(context.Background(), slot(), []byte("data"), "image/png", allow, observeList(t, &facts))
	assertError(t, e, "upload_response_interrupted")
	last := facts[len(facts)-1]
	if got != want || last.ResultURL != want || last.Confirmed || last.ResponseComplete || calls.Load() != 1 {
		t.Fatal("incomplete candidate misclassified or retried")
	}
}
func TestLiveUploadCancellationIsUnknownAndSinglePOST(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		close(received)
		<-r.Context().Done()
	}))
	defer server.Close()
	u := newUploader(t, server.URL+"/upload", NewTransport())
	var facts []uploadFacts
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, err = u.Upload(ctx, slot(), []byte("data"), "image/png", allow, observeList(t, &facts))
	}()
	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("upload not received")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not terminate upload")
	}
	assertError(t, err, "upload_cancelled")
	if calls.Load() != 1 || facts[len(facts)-1].Confirmed {
		t.Fatal("cancel invented remote failure/success or retried")
	}
}
