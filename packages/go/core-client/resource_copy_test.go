package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCopyResourceStreamsMultipleChunksAndRejectsCorruptFinalBytes(t *testing.T) {
	data := bytes.Repeat([]byte("x"), (1<<20)+19)
	sum := sha256.Sum256(data)
	expected := protocol.Resource{ID: "file", ByteSize: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	for _, corrupt := range []bool{false, true} {
		c, err := New("http://127.0.0.1:19310", "dsh-visual-workshop", strings.Repeat("x", 43))
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			var input struct {
				Params struct {
					Offset int64 `json:"offset"`
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Fatal(err)
			}
			start := input.Params.Offset
			end := min(start+(1<<20), expected.ByteSize)
			part := append([]byte{}, data[start:end]...)
			if corrupt && end == expected.ByteSize {
				part[len(part)-1] = 'z'
			}
			chunk := ResourceChunk{Resource: expected, Offset: start, NextOffset: end, EOF: end == expected.ByteSize, Data: base64.StdEncoding.EncodeToString(part)}
			raw, _ := json.Marshal(chunk)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw)), Header: make(http.Header)}, nil
		})
		var output bytes.Buffer
		err = c.CopyResource(context.Background(), "session", expected, 2<<20, &output)
		if calls != 2 || (err != nil) != corrupt || (!corrupt && !bytes.Equal(output.Bytes(), data)) {
			t.Fatal(calls, err)
		}
	}
}
