package client

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestImmutableResourceReadChecksEveryReceiptAndCompleteHash(t *testing.T) {
	for _, variant := range []string{"valid", "wrong-owner-metadata", "wrong-hash", "wrong-offset", "wrong-eof"} {
		t.Run(variant, func(t *testing.T) {
			c, err := New("http://127.0.0.1:19310", "dsh-audio-annotation", strings.Repeat("x", 43))
			if err != nil {
				t.Fatal(err)
			}
			data := []byte("synthetic original")
			sum := sha256.Sum256(data)
			expected := protocol.Resource{ID: "original", ApplicationID: "core", Name: "recording.wav", MIMEType: "audio/wav", ByteSize: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
			calls := 0
			c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				var request struct {
					Method  string `json:"method"`
					Session string `json:"session"`
					Params  struct {
						ID     string `json:"id"`
						Offset int64  `json:"offset"`
					} `json:"params"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				if request.Method != "resource.chunk" || request.Session != "session" || request.Params.ID != expected.ID {
					t.Fatal("resource scope changed", request)
				}
				chunk := ResourceChunk{Resource: expected, Offset: 0, NextOffset: int64(len(data)), EOF: true, Data: base64.StdEncoding.EncodeToString(data)}
				switch variant {
				case "wrong-owner-metadata":
					chunk.ApplicationID = "foreign"
				case "wrong-hash":
					chunk.Data = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", len(data))))
				case "wrong-offset":
					chunk.Offset = 1
				case "wrong-eof":
					chunk.EOF = false
				}
				raw, _ := json.Marshal(chunk)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header)}, nil
			})
			received, err := c.ResourceBytes(context.Background(), "session", expected, 1000)
			if (variant == "valid") != (err == nil) {
				t.Fatal(variant, err)
			}
			if variant == "valid" && string(received) != string(data) {
				t.Fatal("original changed")
			}
			if calls != 1 {
				t.Fatal("unexpected read requests", calls)
			}
		})
	}
}
