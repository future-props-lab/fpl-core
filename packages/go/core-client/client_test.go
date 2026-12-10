package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestClientBindsApplicationAndDoesNotRetryUnknownWrites(t *testing.T) {
	c, err := New("http://127.0.0.1:19310", "dsh-thought-workshop", strings.Repeat("x", 43))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("x", 43) {
			t.Fatal("application credential boundary changed")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["application_id"] != "dsh-thought-workshop" {
			t.Fatal("caller could impersonate another app")
		}
		return nil, errors.New("connection lost after sending")
	})
	if _, err := c.PeerGrant(context.Background(), protocol.PeerGrantRequest{ApplicationID: "dsh-video-editor"}); err == nil {
		t.Fatal("unknown write reported success")
	}
	if calls != 1 {
		t.Fatal("write automatically retried", calls)
	}
}
func TestClientOnlyAcceptsExplicitLoopbackAndKeepsStatus(t *testing.T) {
	for _, url := range []string{"https://remote.invalid", "http://127.0.0.1", "http://user@127.0.0.1:19310", "http://127.0.0.1:19310/another", "http://127.0.0.1:19310?token=bad"} {
		if _, err := New(url, "dsh-thought-workshop", strings.Repeat("x", 43)); err == nil {
			t.Fatal("invalid Core origin accepted", url)
		}
	}
	c, err := New("http://127.0.0.1:19310", "dsh-thought-workshop", strings.Repeat("x", 43))
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"code":"forbidden","detail":"应用授权已撤销"}`)), Header: make(http.Header)}, nil
	})
	_, err = c.Introspect(context.Background(), "synthetic-session")
	var problem *Error
	if !errors.As(err, &problem) || problem.Status != 403 || problem.Code != "forbidden" {
		t.Fatal("status/code lost", err)
	}
	var public *fault.Error
	if !errors.As(err, &public) || public.Status != 403 || public.Code != "forbidden" {
		t.Fatal("application problem response lost upstream status", err)
	}
	if err := c.http.CheckRedirect(&http.Request{}, nil); err != http.ErrUseLastResponse {
		t.Fatal("redirects may forward private app credentials")
	}
}
