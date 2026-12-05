package videoprovider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func access() Access {
	return Access{Authorize: func(context.Context) error { return nil }, ResolveCredential: func(context.Context) (string, error) { return "fixture-private-key", nil }}
}
func client(t *testing.T, kind string, handler http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	c, e := NewClient(kind, s.URL, s.Client().Transport)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func prepared(t *testing.T, kind string) Prepared {
	t.Helper()
	model := U17
	if kind == AutoDL {
		model = "minimax_h3_lightx2v_no_pic"
	}
	seed := uint64(17)
	p, e := Prepare(kind, model, []byte(`{"prompt":"中文测试"}`), Defaults{Seed: &seed, ClientID: "fpl-test"})
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func assertFault(t *testing.T, e error, code string, attempted bool) {
	t.Helper()
	var f *Fault
	if !errors.As(e, &f) || f.Code != code || f.Attempted != attempted {
		t.Fatalf("unexpected safe fault: %v", e)
	}
	if strings.Contains(fmt.Sprintf("%+v", e), "fixture-private") {
		t.Fatal("secret leaked in error")
	}
}
func TestSubmitExactContractsAndEscapedPollPath(t *testing.T) {
	for _, kind := range []string{AutoDL, Zealman} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32
			c := client(t, kind, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				want := "fixture-private-key"
				if kind == Zealman {
					want = "Bearer " + want
				}
				if r.Header.Get("Authorization") != want {
					t.Error("wrong auth contract")
				}
				if n == 1 {
					if r.Method != "POST" {
						t.Error("not POST")
					}
					raw, _ := io.ReadAll(r.Body)
					m, e := decodeObject(raw, 64<<20)
					if e != nil {
						t.Error(e)
					}
					if kind == AutoDL {
						if r.URL.Path != "/api/v1/comfyui/comfyui_workflow/minimax_h3_lightx2v_no_pic" || m["resolution"] != "768p竖" {
							t.Error("wrong AutoDL wire")
						}
						fmt.Fprint(w, `{"code":"success","data":{"task_id":"task/id ?"}}`)
					} else {
						if r.URL.Path != "/api/workflow/generate" || m["client_id"] != "fpl-test" || m["workflow_id"] != U17 {
							t.Error("wrong ZEALMAN wire")
						}
						fmt.Fprint(w, `{"prompt_id":"task/id ?"}`)
					}
					return
				}
				if r.Method != "GET" {
					t.Error("poll submitted request")
				}
				if kind == AutoDL {
					if !strings.HasSuffix(r.URL.EscapedPath(), "task%2Fid%20%3F") {
						t.Error("unescaped task ID")
					}
					fmt.Fprint(w, `{"code":"success","data":{"status":"completed","results":[{"type":"video","url":"https://result.example/private"}]}}`)
				} else {
					if r.URL.Query().Get("prompt_id") != "task/id ?" {
						t.Error("bad prompt query")
					}
					fmt.Fprint(w, `{"results":[{"type":"video","url":"/private/result.mp4"}]}`)
				}
			})
			o, e := c.Submit(context.Background(), access(), prepared(t, kind), nil)
			if e != nil || !o.HasTaskID() {
				t.Fatalf("submit %v", e)
			}
			o, e = c.Poll(context.Background(), access(), "task/id ?")
			if e != nil || o.State() != "completed" || !o.HasResultURL() {
				t.Fatalf("poll %v", e)
			}
			if calls.Load() != 2 {
				t.Fatal("unexpected retries")
			}
			raw, _ := o.PrivateJSON()
			if !strings.Contains(string(raw), "result") {
				t.Fatal("private result absent")
			}
			if _, e = jsonPublic(o); e == nil {
				t.Fatal("public URL serialization")
			}
		})
	}
}
func jsonPublic(o Observation) ([]byte, error) { return o.MarshalJSON() }
func TestEndpointSourceSafetyAndZealmanRootNormalization(t *testing.T) {
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("constructor performed HTTP"); return nil, nil })
	for _, raw := range []string{"http://remote.example", "https://user:password@example.test", "file:///tmp/x", "https:///missing"} {
		if _, e := NewClient(Zealman, raw, rt); e == nil {
			t.Fatal("unsafe endpoint accepted")
		}
	}
	c, e := NewClient(Zealman, " https://fixture.example/prefix/?ignored=x#fragment ", rt)
	if e != nil || c.root != "https://fixture.example/prefix" {
		t.Fatal("source ZEALMAN root differs")
	}
	if _, e := NewClient(AutoDL, "https://fixture.example/?ambiguous=x", rt); e == nil {
		t.Fatal("ambiguous AutoDL endpoint accepted")
	}
	if _, e := NewClient(AutoDL, "", nil); e == nil {
		t.Fatal("implicit transport permitted")
	}
}
func TestLateAuthorizationRetainsPositivePrivateFacts(t *testing.T) {
	for _, op := range []string{"submit", "poll", "upload"} {
		t.Run(op, func(t *testing.T) {
			var revoked atomic.Bool
			var checks atomic.Int32
			c := client(t, Zealman, func(w http.ResponseWriter, r *http.Request) {
				revoked.Store(true)
				switch op {
				case "submit":
					fmt.Fprint(w, `{"prompt_id":"private-id"}`)
				case "poll":
					fmt.Fprint(w, `{"outputs":[{"type":"video","url":"/private-url"}]}`)
				case "upload":
					fmt.Fprint(w, `{"name":"private-file","subfolder":"private-folder"}`)
				}
			})
			a := access()
			a.Authorize = func(context.Context) error {
				checks.Add(1)
				if revoked.Load() {
					return errors.New("fixture-private-key")
				}
				return nil
			}
			var o Observation
			var e error
			switch op {
			case "submit":
				o, e = c.Submit(context.Background(), a, prepared(t, Zealman), nil)
			case "poll":
				o, e = c.Poll(context.Background(), a, "private-id")
			case "upload":
				o, e = c.Upload(context.Background(), a, ReferenceStream{Slot: ReferenceSlot{"ref", "image", ""}, MIME: "image/png", Name: "fpl-fixture.png", Size: 4, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("data")), nil }})
			}
			assertFault(t, e, "authorization_revoked", true)
			raw, _ := o.PrivateJSON()
			if !strings.Contains(string(raw), "private-") {
				t.Fatal("lost confirmed private fact on late authorization")
			}
			if op == "submit" && !o.HasTaskID() || op == "poll" && !o.HasResultURL() || op == "upload" && o.State() != "uploaded" {
				t.Fatal("confirmed fact discarded")
			}
			if checks.Load() < 3 {
				t.Fatal("missing fresh checks")
			}
		})
	}
}

type interruptedBody struct {
	data string
	done bool
}

func (b *interruptedBody) Read(p []byte) (int, error) {
	if b.done {
		return 0, io.ErrUnexpectedEOF
	}
	b.done = true
	return copy(p, b.data), io.ErrUnexpectedEOF
}
func (*interruptedBody) Close() error { return nil }
func TestInterruptedCompleteResponseRetainsIDAndNeverRetries(t *testing.T) {
	var n atomic.Int32
	c, e := NewClient(Zealman, "https://fixture.example", roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n.Add(1)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: &interruptedBody{data: `{"prompt_id":"accepted-id"}`}, Request: r}, nil
	}))
	if e != nil {
		t.Fatal(e)
	}
	o, e := c.Submit(context.Background(), access(), prepared(t, Zealman), nil)
	assertFault(t, e, "response_interrupted", true)
	if !o.HasTaskID() || n.Load() != 1 {
		t.Fatal("confirmed ID lost or duplicate submission")
	}
}
func TestTransportCancellationIsUnknownNotFailed(t *testing.T) {
	var n atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	c, e := NewClient(Zealman, "https://fixture.example", roundTripFunc(func(*http.Request) (*http.Response, error) {
		n.Add(1)
		cancel()
		return nil, errors.New("fixture-private-key https://private.example")
	}))
	if e != nil {
		t.Fatal(e)
	}
	o, e := c.Submit(ctx, access(), prepared(t, Zealman), nil)
	assertFault(t, e, "authorization_revoked", true)
	if o.State() != "unknown" || n.Load() != 1 {
		t.Fatal("cancel fabricated provider failure")
	}
	var f *Fault
	errors.As(e, &f)
	if !f.Uncertain {
		t.Fatal("cancellation must remain uncertain")
	}
}
func TestRevokedOrMissingAccessNeverSends(t *testing.T) {
	c, e := NewClient(Zealman, "https://fixture.example", roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("unauthorized outbound request"); return nil, nil }))
	if e != nil {
		t.Fatal(e)
	}
	for _, a := range []Access{{}, {Authorize: func(context.Context) error { return errors.New("secret") }, ResolveCredential: access().ResolveCredential}, {Authorize: access().Authorize, ResolveCredential: func(context.Context) (string, error) { return "", errors.New("secret") }}} {
		_, e = c.Submit(context.Background(), a, prepared(t, Zealman), nil)
		if e == nil {
			t.Fatal("missing gate")
		}
	}
}
func TestResponseLimitsRedirectAndInvalidResponsesDoNotRetry(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{{"redirect", `{"prompt_id":"not-accepted"}`, 302}, {"error", `{"error":"fixture-private-key"}`, 400}, {"malformed", `{"prompt_id":`, 200}, {"duplicate", `{"prompt_id":"a","prompt_id":"b"}`, 200}, {"too-big", `{"prompt_id":"` + strings.Repeat("a", 2<<20) + `"}`, 200}, {"transient", `{"prompt_id":"not-accepted"}`, 503}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c := client(t, Zealman, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", "/retry-must-not-follow")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			o, e := c.Submit(context.Background(), access(), prepared(t, Zealman), nil)
			if e == nil || o.HasTaskID() || calls.Load() != 1 || o.State() != "unknown" {
				t.Fatal("invalid response retried or accepted")
			}
			if strings.Contains(e.Error(), "fixture-private-key") {
				t.Fatal("upstream body leaked")
			}
		})
	}
}
func TestUploadMultipartAndExactReferenceSize(t *testing.T) {
	var calls atomic.Int32
	c := client(t, Zealman, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/api/comfy/upload/file" {
			t.Error("wrong upload endpoint")
		}
		if e := r.ParseMultipartForm(1 << 20); e != nil {
			t.Error(e)
			return
		}
		defer r.MultipartForm.RemoveAll()
		file, h, e := r.FormFile("file")
		if e != nil {
			t.Error(e)
			return
		}
		defer file.Close()
		raw, _ := io.ReadAll(file)
		if h.Filename != "fpl-fixture.png" || string(raw) != "data" || r.FormValue("overwrite") != "false" || h.Header.Get("Content-Type") != "image/png" {
			t.Error("wrong multipart contract")
		}
		fmt.Fprint(w, `{"name":"opaque.png","subfolder":"folder"}`)
	})
	stream := ReferenceStream{Slot: ReferenceSlot{"ref", "image", ""}, MIME: "image/png", Name: "fpl-fixture.png", Size: 4, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("data")), nil }}
	o, e := c.Upload(context.Background(), access(), stream)
	if e != nil || o.data.UploadName != "folder/opaque.png" {
		t.Fatal("upload result")
	}
	for _, size := range []int64{3, 5, maxReferences + 1, -1} {
		stream.Size = size
		if _, e = c.Upload(context.Background(), access(), stream); e == nil {
			t.Fatal("size mismatch accepted")
		}
	}
	if calls.Load() != 1 {
		t.Fatal("invalid reference sent")
	}
}
