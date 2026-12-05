package toolapi

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func allow(context.Context) error { return nil }

func TestHTTPUsesExplicitCredentialsAndNeverFollowsRedirectsOrProxy(t *testing.T) {
	var calls, proxyCalls, redirectCalls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { proxyCalls.Add(1); w.WriteHeader(502) }))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirectCalls.Add(1) }))
	defer redirect.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer synthetic-secret" || r.Header.Get("Proxy-Authorization") != "explicit-synthetic-header" {
			t.Error("unexpected credentials")
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"message":"中文"}` {
			t.Error("request body changed", string(body))
		}
		w.Header().Set("Location", redirect.URL)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(307)
		fmt.Fprint(w, "synthetic-secret was not forwarded")
	}))
	defer server.Close()
	out, err := (HTTP{}).Invoke(context.Background(), HTTPRequest{
		Method: "POST", URL: server.URL, Body: []byte(`{"message":"中文"}`),
		Headers: http.Header{"Authorization": {"Bearer synthetic-secret"}, "Proxy-Authorization": {"explicit-synthetic-header"}}, Secrets: []string{"synthetic-secret"},
	}, allow)
	if err != nil || !out.Complete || !out.Dispatched || out.StatusCode != 307 || out.ContentType != "text/plain" || out.Preview != "[REDACTED] was not forwarded" {
		t.Fatalf("observation=%+v err=%v", out, err)
	}
	if calls.Load() != 1 || proxyCalls.Load() != 0 || redirectCalls.Load() != 0 {
		t.Fatal("replayed or redirected request")
	}
}

func TestHTTPIncompleteResponseIsUnknownAndRetainsSafePartialOutput(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		fmt.Fprint(conn, "HTTP/1.1 200 OK\r\nContent-Length: 100\r\nContent-Type: text/plain\r\n\r\npartial-synthetic-secret")
	}))
	defer server.Close()
	out, err := (HTTP{}).Invoke(context.Background(), HTTPRequest{Method: "POST", URL: server.URL, Secrets: []string{"synthetic-secret"}}, allow)
	if err != nil || out.Complete || !out.Dispatched || out.ErrorCode != "response_incomplete" || out.Preview != "partial-[REDACTED]" || calls.Load() != 1 {
		t.Fatalf("observation=%+v err=%v", out, err)
	}
}

func TestHTTPBoundsDecompressedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		writer := gzip.NewWriter(w)
		defer writer.Close()
		io.WriteString(writer, strings.Repeat("x", ResponseLimit+1))
	}))
	defer server.Close()
	out, err := (HTTP{}).Invoke(context.Background(), HTTPRequest{Method: "GET", URL: server.URL}, allow)
	if err != nil || out.Complete || !out.Dispatched || out.ErrorCode != "response_too_large" || len(out.Preview) != PreviewLimit {
		t.Fatalf("observation flags=%v/%v/%s preview=%d err=%v", out.Complete, out.Dispatched, out.ErrorCode, len(out.Preview), err)
	}
}

func TestHTTPRequiresCurrentAuthorizationBeforeAndAfterNetwork(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, "confirmed") }))
	defer server.Close()
	denied := errors.New("synthetic revoked")
	request := HTTPRequest{Method: "POST", URL: server.URL}
	out, err := (HTTP{}).Invoke(context.Background(), request, func(context.Context) error { return denied })
	if !errors.Is(err, denied) || out.Dispatched || calls.Load() != 0 {
		t.Fatal("revoked request dispatched")
	}
	out, err = (HTTP{}).Invoke(context.Background(), request, nil)
	if err != nil || out.ErrorCode != "authorization_required" || calls.Load() != 0 {
		t.Fatal("missing authorization dispatched")
	}
	checks := 0
	out, err = (HTTP{}).Invoke(context.Background(), request, func(context.Context) error {
		checks++
		if checks == 2 {
			return denied
		}
		return nil
	})
	if !errors.Is(err, denied) || !out.Complete || !out.Dispatched || out.Preview != "confirmed" || calls.Load() != 1 {
		t.Fatal("lost private confirmed outcome after revocation", out, err)
	}
}

func TestHTTPCancelDoesNotRetryOrExposePrivateURL(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan Observation, 1)
	go func() {
		out, _ := (HTTP{}).Invoke(ctx, HTTPRequest{Method: "GET", URL: server.URL + "/?private=synthetic-secret"}, allow)
		done <- out
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not arrive")
	}
	cancel()
	select {
	case out := <-done:
		if out.Complete || !out.Dispatched || out.ErrorCode != "cancelled_or_timeout" || strings.Contains(fmt.Sprint(out), "synthetic-secret") || calls.Load() != 1 {
			t.Fatal("incorrect cancellation outcome", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not reclaim request")
	}
}

func TestHTTPRejectsUnsafeOrUnassembledTargetsWithoutDispatch(t *testing.T) {
	for _, endpoint := range []string{"file:///tmp/private", "http://user:password@localhost/", "http://0.0.0.0/", "http://169.254.0.1/", "https://core.invalid/demo/echo"} {
		out, err := (HTTP{}).Invoke(context.Background(), HTTPRequest{Method: "POST", URL: endpoint}, allow)
		if err != nil || out.Dispatched || out.Complete || out.ErrorCode == "" {
			t.Fatal("invalid endpoint accepted", out, err)
		}
	}
}

func TestPreviewRedactsBeforeClippingAndDecodesLikeSource(t *testing.T) {
	secret := "synthetic\"secret/中文"
	body := strings.Repeat("a", PreviewLimit-4) + secret + " remainder"
	clipped := preview([]byte(body), []string{secret}, false)
	if strings.Contains(clipped, "synt") || !strings.HasSuffix(clipped, "[RED") {
		t.Fatal("secret prefix leaked across clipping boundary")
	}
	for _, tc := range []struct{ input, want string }{
		{"a\xff\xffb", "a��b"}, {"a\xe2\x82", "a�"}, {"a\xed\xa0\x80", "a���"},
	} {
		if got := previewText([]byte(tc.input)); got != tc.want {
			t.Fatalf("decoded=%q want=%q", got, tc.want)
		}
	}
	if got := previewText([]byte(strings.Repeat("a", PreviewLimit-1) + "中")); !strings.HasSuffix(got, "�") {
		t.Fatal("byte preview boundary changed")
	}
	if got := preview([]byte("private"), nil, true); got != "敏感结果已隐藏" {
		t.Fatal("sensitive output exposed")
	}
	escaped, err := jsonio.PythonJSONASCIICompact(secret)
	if err != nil {
		t.Fatal(err)
	}
	if got := preview(escaped, []string{secret}, false); got != `"[REDACTED]"` {
		t.Fatal("escaped secret exposed", got)
	}
}

func previewText(value []byte) string { return preview(value, nil, false) }
