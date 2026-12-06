package client

import (
	"context"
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
