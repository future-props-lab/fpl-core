package imageprovider

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"strings"
)

type referenceReader struct {
	source        io.Reader
	ctx           context.Context
	access        Access
	expected      Reference
	hash          hash.Hash
	read, checked int64
	finished      bool
}

func (r *referenceReader) Read(p []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, failure("reference_interrupted", true)
	}
	if r.read-r.checked >= 64<<10 || r.read == 0 {
		if e := authorize(r.ctx, r.access); e != nil {
			return 0, e
		}
		r.checked = r.read
	}
	n, e := r.source.Read(p)
	if n > 0 {
		r.read += int64(n)
		if r.read > r.expected.size {
			return 0, failure("reference_changed", true)
		}
		r.hash.Write(p[:n])
	}
	if e == io.EOF {
		if r.read != r.expected.size || hex.EncodeToString(r.hash.Sum(nil)) != r.expected.sha256 || authorize(r.ctx, r.access) != nil {
			return 0, failure("reference_changed", true)
		}
		r.finished = true
	}
	return n, e
}

func wireParts(p Prepared, refs []Reference) ([]byte, int64, error) {
	if p.model != SeedreamModel || len(refs) != len(p.references) {
		return nil, 0, failure("reference_mismatch", false)
	}
	body := map[string]any{"model": p.model, "prompt": p.prompt, "size": p.size, "response_format": "url", "sequential_image_generation": "disabled", "watermark": true}
	raw, e := json.Marshal(body)
	if e != nil {
		return nil, 0, failure("invalid_request", false)
	}
	if len(refs) == 0 {
		return raw, int64(len(raw)), nil
	}
	prefix := append(raw[:len(raw)-1], []byte(`,"image":[`)...)
	length := int64(len(prefix) + 2)
	for i, r := range refs {
		if r.slot != p.references[i] || r.open == nil || !validMIME(r.mime) || r.size < 0 || r.size > MaxReferenceBytes || !validSHA(r.sha256) {
			return nil, 0, failure("reference_mismatch", false)
		}
		length += int64(len(`"data:`)+len(r.mime)+len(`;base64,"`)) + ((r.size+2)/3)*4
		if i > 0 {
			length++
		}
	}
	return prefix, length, nil
}
func streamBody(ctx context.Context, a Access, prefix []byte, refs []Reference, files []io.ReadCloser) (*io.PipeReader, <-chan error) {
	input, output := io.Pipe()
	done := make(chan error, 1)
	go func() {
		var err error
		defer func() {
			if err != nil {
				err = failure("request_stream_unconfirmed", true)
			}
			output.CloseWithError(err)
			done <- err
			close(done)
		}()
		if err = authorize(ctx, a); err != nil {
			return
		}
		if _, err = output.Write(prefix); err != nil {
			return
		}
		if len(refs) == 0 {
			return
		}
		for i, ref := range refs {
			if i > 0 {
				if _, err = io.WriteString(output, ","); err != nil {
					return
				}
			}
			if _, err = io.WriteString(output, `"data:`+ref.mime+`;base64,`); err != nil {
				return
			}
			reader := &referenceReader{source: files[i], ctx: ctx, access: a, expected: ref, hash: sha256.New()}
			encoder := base64.NewEncoder(base64.StdEncoding, output)
			_, err = io.CopyBuffer(encoder, reader, make([]byte, 64<<10))
			if err != nil {
				return
			}
			if err = encoder.Close(); err != nil {
				return
			}
			if !reader.finished {
				err = failure("reference_changed", true)
				return
			}
			if _, err = io.WriteString(output, `"`); err != nil {
				return
			}
		}
		_, err = io.Copy(output, strings.NewReader("]}"))
	}()
	return input, done
}
