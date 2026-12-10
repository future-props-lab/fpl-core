package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestInProcessSDKUsesHandlerAndNeverFollowsExternalRedirect(t *testing.T) {
	calls := 0
	c, err := NewInProcess("http://127.0.0.1:19872", "dsh-visual-workshop", strings.Repeat("c", 40), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Host != "127.0.0.1:19872" || r.RequestURI != "/ready" {
			t.Error("wrong server request")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ready":true,"service":"fpl-core","runtime":"go","instance":"local"}`)
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Health(context.Background()); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	r, _ := http.NewRequest("GET", "http://127.0.0.1:19873/ready", nil)
	if _, err = c.http.Do(r); err == nil || calls != 1 {
		t.Fatal("escaped local namespace", calls)
	}
}

func TestInProcessStreamingCloseAndContextCancellationReleaseProvider(t *testing.T) {
	done := make(chan struct{})
	transport := &localTransport{origin: "http://127.0.0.1:19872", handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		w.(http.Flusher).Flush()
		for {
			if _, err := w.Write(make([]byte, 64<<10)); err != nil {
				return
			}
		}
	})}
	r, _ := http.NewRequest("GET", transport.origin+"/original", nil)
	response, err := transport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadFull(response.Body, make([]byte, 17)); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("closed response left provider blocked")
	}
	cancelled := make(chan struct{})
	transport.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done(); close(cancelled) })
	ctx, cancel := context.WithCancel(context.Background())
	r, _ = http.NewRequestWithContext(ctx, "GET", transport.origin+"/wait", nil)
	cancel()
	if _, err = transport.RoundTrip(r); err == nil {
		t.Fatal("cancelled request succeeded")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("provider did not see cancellation")
	}
}

func TestInProcessOriginalTransferRetainsDeclaredLengthAndFullVerification(t *testing.T) {
	for _, kind := range []string{"valid", "wrong-length", "truncated", "hash", "duplicate-length", "invalid-length"} {
		t.Run(kind, func(t *testing.T) {
			body := bytes.Repeat([]byte("original"), 10000)
			m := protocol.SourceOriginal{Schema: 1, AssetID: "11111111-1111-4111-8111-111111111111", ApplicationID: "dsh-presentation-workshop", Filename: "original.txt", MIME: "text/plain", ByteSize: int64(len(body)), SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), ResourceKind: protocol.SourceOriginalKind, Mode: "historical"}
			sdk, err := NewInProcess("http://127.0.0.1:19872", m.ApplicationID, strings.Repeat("c", 40), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/content") {
					json.NewEncoder(w).Encode(m)
					return
				}
				w.Header().Set("Content-Type", m.MIME)
				w.Header().Set("Content-Length", fmt.Sprint(m.ByteSize))
				w.Header().Set("X-FPL-Original-SHA256", m.SHA256)
				w.Header().Set("X-FPL-Original-Asset", m.AssetID)
				w.Header().Set("X-FPL-Original-Application", m.ApplicationID)
				switch kind {
				case "wrong-length":
					w.Header().Set("Content-Length", fmt.Sprint(m.ByteSize+1))
				case "duplicate-length":
					w.Header().Add("Content-Length", fmt.Sprint(m.ByteSize))
				case "invalid-length":
					w.Header().Set("Content-Length", "invalid")
				}
				data := body
				if kind == "truncated" {
					data = data[:len(data)-1]
				}
				if kind == "hash" {
					data = bytes.Repeat([]byte("x"), len(body))
				}
				w.Write(data)
			}))
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			err = sdk.CopySourceOriginal(context.Background(), "private-user-session", m, 1<<20, &out)
			if kind == "valid" {
				if err != nil || !bytes.Equal(out.Bytes(), body) {
					t.Fatal("valid in-process original rejected", err)
				}
			} else if err == nil {
				t.Fatal("invalid transfer accepted", kind)
			}
		})
	}
}
