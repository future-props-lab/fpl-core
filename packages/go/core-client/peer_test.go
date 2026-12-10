package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type peerTransport func(*http.Request) (*http.Response, error)

func (f peerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type peerBody struct {
	*strings.Reader
	closed bool
}

func (b *peerBody) Close() error { b.closed = true; return nil }
func TestPeerExactBodyEndpointAndNoReplay(t *testing.T) {
	for _, name := range []string{"success", "lost-reply", "wrong-size", "trailing-body", "non-local-endpoint", "redirect-endpoint", "credential-endpoint", "query-endpoint"} {
		t.Run(name, func(t *testing.T) {
			core, err := New("http://127.0.0.1:19310", "dsh-galgame-workshop", strings.Repeat("c", 32))
			if err != nil {
				t.Fatal(err)
			}
			grants, sends := 0, 0
			core.http.Transport = peerTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/v1/identity/peer-grant" {
					grants++
					var request protocol.PeerGrantRequest
					if json.NewDecoder(r.Body).Decode(&request) != nil {
						t.Fatal("invalid grant input")
					}
					sum := sha256.Sum256([]byte("exact-body"))
					if request.BodySHA256 != hex.EncodeToString(sum[:]) || request.ApplicationID != "dsh-galgame-workshop" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("c", 32) {
						t.Fatal("request body or source identity not bound")
					}
					endpoint := "http://127.0.0.1:9365/__core_peer"
					switch name {
					case "non-local-endpoint":
						endpoint = "https://example.com/__core_peer"
					case "redirect-endpoint":
						endpoint = "http://127.0.0.1:9365/v1/private"
					case "credential-endpoint":
						endpoint = "http://user:secret@127.0.0.1:9365/__core_peer"
					case "query-endpoint":
						endpoint += "?token=wrong"
					}
					raw, _ := json.Marshal(protocol.PeerGrantReceipt{Endpoint: endpoint, Token: "synthetic-peer-grant"})
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header)}, nil
				}
				sends++
				if sends > 1 {
					t.Fatal("disconnected request replayed")
				}
				raw, _ := io.ReadAll(r.Body)
				if r.Method != "POST" || r.URL.String() != "http://127.0.0.1:9365/__core_peer" || r.Header.Get("Authorization") != "Bearer synthetic-peer-grant" || r.Header.Get("X-Core-Peer-Path") != "/_internal/v1/source" || r.Header.Get("Cookie") != "" || r.ContentLength != 10 || string(raw) != "exact-body" {
					t.Fatal("peer transport changed identity, scope or bytes")
				}
				if name == "lost-reply" {
					return nil, errors.New("synthetic disconnected write")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("result")), Header: make(http.Header)}, nil
			})
			body := &peerBody{Reader: strings.NewReader("exact-body")}
			size := int64(10)
			if name == "wrong-size" {
				size = 11
			}
			if name == "trailing-body" {
				body.Reader = strings.NewReader("exact-body-extra")
			}
			response, err := core.Peer(context.Background(), protocol.PeerGrantRequest{TargetService: "annotation", Method: "GET", Path: "/_internal/v1/source"}, "application/json", body, size)
			if body.closed {
				t.Fatal("caller owned input closed")
			}
			if name == "success" {
				if err != nil || response == nil {
					t.Fatal(err)
				}
				response.Body.Close()
				if grants != 1 || sends != 1 {
					t.Fatal("missing request")
				}
				return
			}
			if err == nil || response != nil {
				t.Fatal("invalid peer request accepted")
			}
			if name == "wrong-size" || name == "trailing-body" {
				if grants != 0 || sends != 0 {
					t.Fatal("invalid body issued a grant")
				}
			} else if name == "lost-reply" {
				if grants != 1 || sends != 1 {
					t.Fatal("write attempt count differs")
				}
			} else if grants != 1 || sends != 0 {
				t.Fatal("invalid endpoint used")
			}
		})
	}
}
