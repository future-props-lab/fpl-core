package storage

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"reflect"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

const sourcePlainChunk = 64 << 10

type sourceArchiveCipher interface {
	Encrypt(string) (string, error)
	Decrypt(string) (string, error)
}
type sourceArchiveWriter struct {
	f                 io.Writer
	cipher            sourceArchiveCipher
	buffer            []byte
	plain, ciphertext hash.Hash
	bytes, frames     int64
	tables            map[string]int64
	scope             SourceMaintenanceScope
}

func newSourceArchiveWriter(f io.Writer, c sourceArchiveCipher, scope SourceMaintenanceScope) (*sourceArchiveWriter, error) {
	w := &sourceArchiveWriter{f: f, cipher: c, plain: sha256.New(), ciphertext: sha256.New(), tables: map[string]int64{}, scope: scope}
	if e := w.writeCipher([]byte(sourceArchiveMagic)); e != nil {
		return nil, e
	}
	return w, nil
}
func (w *sourceArchiveWriter) writeCipher(p []byte) error {
	if int64(len(p)) > sourceArchiveMaximum-w.bytes {
		return ErrSourceIntegrations
	}
	n, e := w.f.Write(p)
	if n > 0 {
		w.ciphertext.Write(p[:n])
		w.bytes += int64(n)
	}
	if e != nil {
		return e
	}
	if n != len(p) {
		return io.ErrShortWrite
	}
	return nil
}
func (w *sourceArchiveWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		take := min(sourcePlainChunk-len(w.buffer), len(p))
		w.buffer = append(w.buffer, p[:take]...)
		w.plain.Write(p[:take])
		p = p[take:]
		n += take
		if len(w.buffer) == sourcePlainChunk {
			if e := w.flush(); e != nil {
				return n, e
			}
		}
	}
	return n, nil
}
func (w *sourceArchiveWriter) flush() error {
	if len(w.buffer) == 0 {
		return nil
	}
	encoded, e := w.cipher.Encrypt(string(w.buffer))
	if e != nil {
		return e
	}
	if len(encoded) > 128<<10 {
		return ErrSourceIntegrations
	}
	var head [12]byte
	binary.LittleEndian.PutUint32(head[:4], uint32(len(encoded)))
	binary.LittleEndian.PutUint64(head[4:], uint64(w.frames))
	if e = w.writeCipher(head[:]); e != nil {
		return e
	}
	if e = w.writeCipher([]byte(encoded)); e != nil {
		return e
	}
	w.frames++
	clear(w.buffer)
	w.buffer = w.buffer[:0]
	return nil
}
func (w *sourceArchiveWriter) finish() error { return w.flush() }
func (w *sourceArchiveWriter) seal() error {
	rec := sourceArchiveRecord{Kind: "complete", StreamSHA256: w.plainSHA(), Tables: cloneSourceCounts(w.tables)}
	raw, e := jsonio.Bytes(rec)
	if e != nil {
		return e
	}
	_, e = w.Write(append(raw, '\n'))
	return e
}
func (w *sourceArchiveWriter) plainSHA() string  { return hex.EncodeToString(w.plain.Sum(nil)) }
func (w *sourceArchiveWriter) cipherSHA() string { return hex.EncodeToString(w.ciphertext.Sum(nil)) }

type sourceArchiveReader struct {
	ctx               context.Context
	input             io.Reader
	cipher            sourceArchiveCipher
	plain, ciphertext hash.Hash
	buffer            []byte
	frames            int64
}

func newSourceArchiveReader(ctx context.Context, input io.Reader, c sourceArchiveCipher) (*sourceArchiveReader, error) {
	r := &sourceArchiveReader{ctx: ctx, cipher: c, plain: sha256.New(), ciphertext: sha256.New()}
	r.input = io.TeeReader(input, r.ciphertext)
	magic := make([]byte, len(sourceArchiveMagic))
	if _, e := io.ReadFull(r.input, magic); e != nil || string(magic) != sourceArchiveMagic {
		return nil, ErrSourceIntegrations
	}
	return r, nil
}
func (r *sourceArchiveReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	if len(r.buffer) == 0 {
		var head [12]byte
		n, e := io.ReadFull(r.input, head[:])
		if e == io.EOF && n == 0 {
			return 0, io.EOF
		}
		if e != nil || binary.LittleEndian.Uint64(head[4:]) != uint64(r.frames) {
			return 0, ErrSourceIntegrations
		}
		size := binary.LittleEndian.Uint32(head[:4])
		if size == 0 || size > 128<<10 {
			return 0, ErrSourceIntegrations
		}
		encoded := make([]byte, size)
		if _, e = io.ReadFull(r.input, encoded); e != nil {
			return 0, ErrSourceIntegrations
		}
		plain, e := r.cipher.Decrypt(string(encoded))
		if e != nil || len(plain) == 0 || len(plain) > sourcePlainChunk {
			return 0, ErrSourceIntegrations
		}
		r.buffer = []byte(plain)
		r.frames++
	}
	n := copy(p, r.buffer)
	r.plain.Write(r.buffer[:n])
	r.buffer = r.buffer[n:]
	return n, nil
}
func sourceArchiveLine(r *bufio.Reader) ([]byte, error) {
	var out []byte
	for {
		p, e := r.ReadSlice('\n')
		if len(p) > 12<<20-len(out) {
			return nil, ErrSourceIntegrations
		}
		out = append(out, p...)
		if e == bufio.ErrBufferFull {
			continue
		}
		if e == io.EOF && len(out) != 0 {
			return nil, ErrSourceIntegrations
		}
		return out, e
	}
}
func verifySourceTypedArchive(ctx context.Context, input io.Reader, c sourceArchiveCipher, m sourceMaintenanceManifest) error {
	r, e := newSourceArchiveReader(ctx, input, c)
	if e != nil {
		return e
	}
	lines := bufio.NewReaderSize(r, 64<<10)
	tables := map[string]int64{}
	var current *sourceArchiveRecord
	var seen int64
	bound := false
	sealed := false
	prefix := sha256.New()
	for {
		raw, e := sourceArchiveLine(lines)
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		var rec sourceArchiveRecord
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&rec) != nil || d.Decode(new(any)) != io.EOF {
			return ErrSourceIntegrations
		}
		canonical, e := jsonio.Bytes(rec)
		if e != nil || !bytes.Equal(raw, append(canonical, '\n')) {
			return ErrSourceIntegrations
		}
		if sealed {
			return ErrSourceIntegrations
		}
		switch rec.Kind {
		case "complete":
			if !bound || current == nil || seen != current.Rows || rec.StreamSHA256 != hex.EncodeToString(prefix.Sum(nil)) || !reflect.DeepEqual(rec.Tables, tables) || len(rec.Name) != 0 || len(rec.SQL) != 0 || len(rec.Columns) != 0 || len(rec.Cells) != 0 || rec.RowID != nil || rec.Rows != 0 || rec.Source != nil || rec.KeyDomain != "" {
				return ErrSourceIntegrations
			}
			sealed = true
		case "binding":
			if bound || current != nil || rec.Source == nil || *rec.Source != m.Source || rec.KeyDomain != m.KeyDomain || len(rec.Name) != 0 || len(rec.SQL) != 0 || len(rec.Columns) != 0 || len(rec.Cells) != 0 || rec.RowID != nil || rec.Rows != 0 {
				return ErrSourceIntegrations
			}
			bound = true
		case "table":
			if !bound || rec.Source != nil || rec.KeyDomain != "" {
				return ErrSourceIntegrations
			}
			if current != nil && seen != current.Rows {
				return ErrSourceIntegrations
			}
			key := base64.StdEncoding.EncodeToString(rec.Name)
			if _, exists := tables[key]; exists || len(tables) >= 1024 || rec.Rows < 0 || len(rec.Columns) == 0 || len(rec.Columns) > 2048 || len(rec.Cells) != 0 || rec.RowID != nil {
				return ErrSourceIntegrations
			}
			tables[key] = rec.Rows
			current = &rec
			seen = 0
		case "row":
			if !bound || rec.Source != nil || rec.KeyDomain != "" || current == nil || seen >= current.Rows || !bytes.Equal(rec.Name, current.Name) || len(rec.Columns) != 0 || rec.Rows != 0 || len(rec.SQL) != 0 || len(rec.Cells) != len(current.Columns) {
				return ErrSourceIntegrations
			}
			for _, cell := range rec.Cells {
				if validateSourceArchiveCell(cell) != nil {
					return ErrSourceIntegrations
				}
			}
			seen++
		default:
			return ErrSourceIntegrations
		}
		if rec.Kind != "complete" {
			if rec.StreamSHA256 != "" || len(rec.Tables) != 0 {
				return ErrSourceIntegrations
			}
			prefix.Write(raw)
		}
	}
	if !sealed || current == nil || seen != current.Rows || r.frames != m.Frames || hex.EncodeToString(r.plain.Sum(nil)) != m.PlainSHA256 || hex.EncodeToString(r.ciphertext.Sum(nil)) != m.CipherSHA256 || !reflect.DeepEqual(tables, m.Tables) {
		return ErrSourceIntegrations
	}
	return ctx.Err()
}
