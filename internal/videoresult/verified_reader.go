package videoresult

import (
	"context"
	"encoding/hex"
	"hash"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// The resource library cannot commit its metadata until io.Copy sees EOF. Check
// the original binding/hash/version at that exact boundary, rather than relying
// only on a preflight hash followed by an unchecked second read.
type verifiedReader struct {
	ctx       context.Context
	file      *os.File
	before    os.FileInfo
	expected  protocol.Resource
	authorize func(context.Context) error
	hash      hash.Hash
	bytes     int64
	finished  bool
}

func (r *verifiedReader) Read(p []byte) (int, error) {
	if e := authorize(r.ctx, r.authorize); e != nil {
		return 0, e
	}
	if r.finished {
		return 0, io.EOF
	}
	n, e := r.file.Read(p)
	if n > 0 {
		r.bytes += int64(n)
		r.hash.Write(p[:n])
		if r.bytes > r.expected.ByteSize {
			return 0, problem("original_integrity")
		}
	}
	if authErr := authorize(r.ctx, r.authorize); authErr != nil {
		return 0, authErr
	}
	if e == io.EOF {
		after, statErr := r.file.Stat()
		if statErr != nil || !os.SameFile(r.before, after) || r.before.Size() != after.Size() || r.before.Mode() != after.Mode() || !r.before.ModTime().Equal(after.ModTime()) || r.bytes != r.expected.ByteSize || hex.EncodeToString(r.hash.Sum(nil)) != r.expected.SHA256 {
			return 0, problem("original_integrity")
		}
		r.finished = true
	}
	if e != nil && e != io.EOF {
		return n, problem("original_read_unconfirmed")
	}
	return n, e
}
