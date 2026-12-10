package imageprovider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func assertRejection(t *testing.T, o Observation, err error, known bool, status int) {
	t.Helper()
	var f *Fault
	if !errors.As(err, &f) || !f.Attempted || f.Uncertain == known {
		t.Fatalf("wrong rejection certainty: %v", err)
	}
	expected := "unknown"
	if known {
		expected = "failed"
	}
	if o.State() != expected || o.HasResultURL() {
		t.Fatalf("wrong private rejection state: %s", o.State())
	}
	raw, e := o.PrivateJSON()
	if e != nil {
		t.Fatal(e)
	}
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil || fields["http_status"] != float64(status) || len(fields) != 2 {
		t.Fatal("rejection lost status or retained response contents")
	}
	if strings.Contains(err.Error(), "private-fixture") || strings.Contains(string(raw), "private-fixture") {
		t.Fatal("error body escaped")
	}
	if _, ok := o.InlineResult(); ok {
		t.Fatal("error acquired media capability")
	}
}
func TestCompleteHTTPRejectionsAreKnownForAllJSONRoots(t *testing.T) {
	raw, e := os.ReadFile("testdata/source_rejection_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		SHA   string `json:"source_sha256"`
		Cases []struct {
			Status int
			Body   string
			Known  bool `json:"known_http_rejection"`
			Posts  int
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Cases) != 35 {
		t.Fatal("source rejection fixture")
	}
	source, e := os.ReadFile("../../maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/volcengine_image.py")
	if e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(source)
	if hex.EncodeToString(sum[:]) != fixture.SHA {
		t.Fatal("source changed; regenerate and review rejection vectors")
	}
	for i, v := range fixture.Cases {
		t.Run(fmt.Sprintf("%d/%d", v.Status, i), func(t *testing.T) {
			if !v.Known || v.Posts != 1 {
				t.Fatal("Source did not explicitly reject one POST")
			}
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				w.WriteHeader(v.Status)
				io.WriteString(w, v.Body)
			})
			o, e := c.Submit(context.Background(), access(), basic(t), nil)
			assertRejection(t, o, e, true, v.Status)
			if calls.Load() != 1 {
				t.Fatal("rejected POST retried")
			}
		})
	}
}

func TestKnownRejectionSurvivesLateRevocation(t *testing.T) {
	var revoked atomic.Bool
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		revoked.Store(true)
		w.WriteHeader(401)
		io.WriteString(w, `{"error":"private-fixture"}`)
	})
	a := access()
	a.Authorize = func(context.Context) error {
		if revoked.Load() {
			return errors.New("private-fixture")
		}
		return nil
	}
	o, e := c.Submit(context.Background(), a, basic(t), nil)
	assertRejection(t, o, e, true, 401)
	var f *Fault
	if !errors.As(e, &f) || f.Code != "authorization_revoked" || calls.Load() != 1 {
		t.Fatal("lost authorization signal or retried")
	}
}
func TestIncompleteOrOutOfPolicyRejectionsRemainUnknown(t *testing.T) {
	for _, test := range []struct {
		name, body string
		truncate   bool
		status     int
	}{
		{"truncated-object", `{"error":`, false, 400},
		{"truncated-wire", `{"error":"private-fixture"}`, true, 500},
		{"trailing-data", `{} {}`, false, 429},
		{"invalid-utf8", "\"\xff\"", false, 401},
		{"nonstandard-json", "NaN", false, 400},
		{"too-large", `"` + strings.Repeat("x", 2<<20) + `"`, false, 400},
		{"non-error-status", `{}`, false, 600},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				if test.truncate {
					w.Header().Set("Content-Length", fmt.Sprint(len(test.body)+10))
				}
				w.WriteHeader(test.status)
				io.WriteString(w, test.body)
			})
			o, e := c.Submit(context.Background(), access(), basic(t), nil)
			assertRejection(t, o, e, false, test.status)
			if calls.Load() != 1 {
				t.Fatal("uncertain POST retried")
			}
		})
	}
}

type closeFailure struct{ io.ReadCloser }

func (c closeFailure) Close() error { c.ReadCloser.Close(); return errors.New("private-fixture close") }

type rejectionTransport func(*http.Request) (*http.Response, error)

func (f rejectionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestRejectionCloseAndUploadErrorsRemainUnknown(t *testing.T) {
	for _, mode := range []string{"response-close", "reference-close", "upload-hash"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				w.WriteHeader(400)
				io.WriteString(w, `{"error":"private-fixture"}`)
			}))
			defer server.Close()
			transport := server.Client().Transport
			if mode == "response-close" {
				base := transport
				transport = rejectionTransport(func(r *http.Request) (*http.Response, error) {
					resp, e := base.RoundTrip(r)
					if resp != nil && resp.Body != nil {
						resp.Body = closeFailure{resp.Body}
					}
					return resp, e
				})
			}
			// A controlled transport can observe a complete error response even when its
			// request-body reader failed; upload completion must independently agree.
			if mode == "upload-hash" {
				transport = rejectionTransport(func(r *http.Request) (*http.Response, error) {
					calls.Add(1)
					io.Copy(io.Discard, r.Body)
					return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"error":"private-fixture"}`)), ContentLength: -1}, nil
				})
			}
			c, e := NewClient(server.URL, transport)
			if e != nil {
				t.Fatal(e)
			}
			p := basic(t)
			var refs []Reference
			if mode != "response-close" {
				p, e = Prepare(SeedreamModel, []byte(`{"prompt":"ok","size":"2048x2048","reference_asset_ids":["ref"]}`))
				if e != nil {
					t.Fatal(e)
				}
				sum := sha([]byte("ABC"))
				if mode == "upload-hash" {
					sum = sha([]byte("DEF"))
				}
				ref, e := NewReference(p.References()[0], "image/png", 3, sum, func(context.Context) (io.ReadCloser, error) {
					r := io.NopCloser(strings.NewReader("ABC"))
					if mode == "reference-close" {
						return closeFailure{r}, nil
					}
					return r, nil
				})
				if e != nil {
					t.Fatal(e)
				}
				refs = []Reference{ref}
			}
			o, e := c.Submit(context.Background(), access(), p, refs)
			assertRejection(t, o, e, false, 400)
			if calls.Load() != 1 {
				t.Fatal("POST retried")
			}
		})
	}
}
