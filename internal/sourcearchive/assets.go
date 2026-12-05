package sourcearchive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"golang.org/x/sys/unix"
)

type intent struct {
	Version int                               `json:"version"`
	Key     string                            `json:"key"`
	Stage   string                            `json:"stage"`
	Binding sourceimport.AssetsArchiveBinding `json:"binding"`
}
type stream struct {
	output   io.Writer
	hash     io.Writer
	size     int64
	manifest *manifest
}

func (w *stream) write(ctx context.Context, raw []byte) error {
	if int64(len(raw)) > maxArchive-w.size {
		return ErrInvalid
	}
	for len(raw) > 0 {
		if e := ctx.Err(); e != nil {
			return e
		}
		n := min(len(raw), 64<<10)
		done, e := w.output.Write(raw[:n])
		if done > 0 {
			w.hash.Write(raw[:done])
			w.size += int64(done)
			raw = raw[done:]
		}
		if e != nil {
			return e
		}
		if done != n {
			return io.ErrShortWrite
		}
	}
	return nil
}
func (w *stream) fact(ctx context.Context, f sourceimport.AssetsArchiveFact) error {
	if len(f.Payload) == 0 || len(f.Payload) > maxFrame {
		return ErrInvalid
	}
	m := w.manifest
	switch f.Kind {
	case 'T':
		if f.OwnerClass != 0 || len(f.Table) == 0 || f.Rows < 0 || len(m.Tables) >= m.Binding.Tables {
			return ErrInvalid
		}
		if len(m.Tables) > 0 {
			last := m.Tables[len(m.Tables)-1]
			if last.Rows != last.ExpectedRows || bytes.Compare(last.Name, f.Table) >= 0 {
				return ErrInvalid
			}
		}
		m.Tables = append(m.Tables, tableProof{Name: append([]byte(nil), f.Table...), Known: f.KnownTable, ExpectedRows: f.Rows, SchemaSHA256: digest(f.Payload)})
	case 'R':
		if len(m.Tables) == 0 {
			return ErrInvalid
		}
		last := &m.Tables[len(m.Tables)-1]
		if !bytes.Equal(last.Name, f.Table) || last.Rows >= last.ExpectedRows {
			return ErrInvalid
		}
		last.Rows++
		switch f.OwnerClass {
		case 'K':
			m.Counts.Known++
		case 'U':
			m.Counts.Unknown++
		case 'G':
			m.Counts.Global++
		case 'X':
			m.Counts.Unclassified++
		default:
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	var h [10]byte
	h[0] = f.Kind
	h[1] = f.OwnerClass
	binary.LittleEndian.PutUint64(h[2:], uint64(len(f.Payload)))
	if e := w.write(ctx, h[:]); e != nil {
		return e
	}
	return w.write(ctx, f.Payload)
}
func closure(m manifest) error {
	if m.Version != 1 || !validBinding(m.Binding) || m.Key != sourceKey(m.Binding) || len(m.Tables) != m.Binding.Tables {
		return ErrInvalid
	}
	rows := 0
	for i, t := range m.Tables {
		if len(t.Name) == 0 || (i > 0 && bytes.Compare(m.Tables[i-1].Name, t.Name) >= 0) || t.Rows != t.ExpectedRows || t.Rows < 0 || t.Rows > m.Binding.Rows || !validHash(t.SchemaSHA256) {
			return ErrInvalid
		}
		rows += t.Rows
	}
	if rows != m.Binding.Rows || m.Counts.Known > rows || m.Counts.Unknown > rows || m.Counts.Global > rows || m.Counts.Unclassified > rows || m.Counts.Known < 0 || m.Counts.Unknown < 0 || m.Counts.Global < 0 || m.Counts.Unclassified < 0 || m.Counts.Known+m.Counts.Unknown+m.Counts.Global+m.Counts.Unclassified != rows {
		return ErrInvalid
	}
	return nil
}
func receipt(m manifest, raw []byte) Receipt {
	return Receipt{Key: m.Key, Source: m.Binding.Source, Scope: m.Binding.Scope, FirstPlanSHA256: m.Binding.PlanSHA256, OriginOwnerSHA256: digest([]byte(m.Binding.OriginOwnerID)), ManifestSHA256: digest(raw), FactsSHA256: m.SHA256, Bytes: m.Bytes, Tables: m.Binding.Tables, Rows: m.Binding.Rows}
}

// WriteAssets accepts only an unrevoked, source-verified plan. A completed full
// source archive is shared across owner plans; incomplete intents block retries.
// Returned error always wins over a receipt: a nonzero receipt alongside error
// is retained evidence, not confirmation that current source verification passed.
func (s *Store) WriteAssets(ctx context.Context, p sourceimport.AssetsPlan) (out Receipt, resultErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.check(); e != nil {
		return out, e
	}
	var binding sourceimport.AssetsArchiveBinding
	if e := p.WithArchiveBinding(ctx, func(b sourceimport.AssetsArchiveBinding) error {
		binding = b
		if !validBinding(b) {
			return ErrInvalid
		}
		return nil
	}); e != nil {
		return out, e
	}
	key := sourceKey(binding)
	if _, e := s.archives.Lstat(key); e == nil {
		e = p.WithArchiveBinding(ctx, func(b sourceimport.AssetsArchiveBinding) error {
			var err error
			out, err = s.verify(ctx, key)
			if err != nil {
				return err
			}
			if out.Source != b.Source || out.Scope != b.Scope {
				return ErrInvalid
			}
			return nil
		})
		return out, e
	} else if !os.IsNotExist(e) {
		return out, e
	}
	intents, _, e := child(s.root, "intents")
	if e != nil {
		return out, e
	}
	defer intents.Close()
	if _, e = intents.Lstat(key + ".json"); !os.IsNotExist(e) {
		if e != nil {
			return out, e
		}
		return out, ErrPending
	}
	stage := ".pending-" + randomID()
	// Publish the intent before accepting any source bytes. Even partial intent
	// writes cause a fail-closed retry; no unknown partial stage is overwritten.
	if e = exclusiveJSON(ctx, intents, key+".json", intent{1, key, stage, binding}); e != nil {
		return out, e
	}
	if e = s.archives.Mkdir(stage, 0700); e != nil {
		return out, e
	}
	if e = syncRoot(s.archives); e != nil {
		return out, e
	}
	dir, _, e := child(s.archives, stage)
	if e != nil {
		return out, e
	}
	defer dir.Close()
	f, e := dir.OpenFile("facts.bin", os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if e != nil {
		return out, e
	}
	defer func() { resultErr = errors.Join(resultErr, f.Sync(), f.Close()) }()
	h := sha256.New()
	m := manifest{Version: 1, Key: key, Binding: binding}
	w := stream{output: f, hash: h, manifest: &m}
	if e = w.write(ctx, []byte(magic)); e != nil {
		return out, e
	}
	got, e := p.VisitArchiveFacts(ctx, func(fact sourceimport.AssetsArchiveFact) error {
		if e := s.check(); e != nil {
			return e
		}
		if e := w.fact(ctx, fact); e != nil {
			return e
		}
		return s.step("frame")
	})
	if e != nil {
		return out, e
	}
	if got != binding {
		return out, ErrInvalid
	}
	if e = closure(m); e != nil {
		return out, e
	}
	if e = f.Sync(); e != nil {
		return out, e
	}
	if e = syncRoot(dir); e != nil {
		return out, e
	}
	m.Bytes = w.size
	m.SHA256 = hex.EncodeToString(h.Sum(nil))
	if e = s.step("facts-synced"); e != nil {
		return out, e
	}
	if e = exclusiveJSON(ctx, dir, "manifest.json", m); e != nil {
		return out, e
	}
	if _, e = s.verifyChild(ctx, stage); e != nil {
		return out, e
	}
	e = p.WithArchiveBinding(ctx, func(b sourceimport.AssetsArchiveBinding) error {
		if b != binding {
			return ErrInvalid
		}
		if e := s.check(); e != nil {
			return e
		}
		if e := s.step("before-publish"); e != nil {
			return e
		}
		return s.directory.PublishDirectory(ctx, stage, key, func() error {
			if e := ctx.Err(); e != nil {
				return e
			}
			return s.check()
		})
	})
	if e != nil {
		// rename/fsync acknowledgement may be unknown. Query the exact target only;
		// never create a replacement archive or discard the surviving staging bytes.
		if r, ve := s.verify(ctx, key); ve == nil {
			out = r
		}
		return out, e
	}
	e = p.WithArchiveBinding(ctx, func(b sourceimport.AssetsArchiveBinding) error {
		if b != binding {
			return ErrInvalid
		}
		var err error
		out, err = s.verify(ctx, key)
		return err
	})
	if e != nil {
		return out, e
	}
	return out, s.step("published")
}

// Verify re-reads all immutable bytes and closure. This grants no account scope.
func (s *Store) Verify(ctx context.Context, key string) (Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.verify(ctx, key)
}
func (s *Store) verify(ctx context.Context, key string) (Receipt, error) {
	if !validHash(key) {
		return Receipt{}, ErrInvalid
	}
	return s.verifyChild(ctx, key)
}
func (s *Store) verifyChild(ctx context.Context, name string) (out Receipt, err error) {
	if e := s.check(); e != nil {
		return out, e
	}
	if e := ctx.Err(); e != nil {
		return out, e
	}
	dir, dirInfo, e := child(s.archives, name)
	if e != nil {
		return out, e
	}
	defer dir.Close()
	var m manifest
	if e = readJSON(dir, "manifest.json", &m); e != nil {
		return out, e
	}
	if e = closure(m); e != nil {
		return out, e
	}
	if name[0] != '.' && name != m.Key {
		return out, ErrInvalid
	}
	if m.Bytes < int64(len(magic)) || m.Bytes > maxArchive || !validHash(m.SHA256) {
		return out, ErrInvalid
	}
	raw, e := json.Marshal(m)
	if e != nil {
		return out, e
	}
	f, e := dir.OpenFile("facts.bin", os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return out, e
	}
	defer f.Close()
	var version unix.Stat_t
	if unix.Fstat(int(f.Fd()), &version) != nil {
		return out, ErrInvalid
	}
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Mode().Perm() != 0600 || before.Size() != m.Bytes {
		return out, ErrInvalid
	}
	h := sha256.New()
	reader := io.TeeReader(f, h)
	prefix := make([]byte, len(magic))
	if _, e = io.ReadFull(reader, prefix); e != nil || string(prefix) != magic {
		return out, ErrInvalid
	}
	total := int64(len(magic))
	table := -1
	seenRows := 0
	c := counts{}
	var buffer [64 << 10]byte
	for total < m.Bytes {
		if e = ctx.Err(); e != nil {
			return out, e
		}
		var head [10]byte
		if _, e = io.ReadFull(reader, head[:]); e != nil {
			return out, ErrInvalid
		}
		total += 10
		n := binary.LittleEndian.Uint64(head[2:])
		if n == 0 || n > maxFrame || int64(n) > m.Bytes-total {
			return out, ErrInvalid
		}
		switch head[0] {
		case 'T':
			if head[1] != 0 {
				return out, ErrInvalid
			}
			if table >= 0 && seenRows != m.Tables[table].Rows {
				return out, ErrInvalid
			}
			table++
			seenRows = 0
			if table >= len(m.Tables) {
				return out, ErrInvalid
			}
		case 'R':
			if table < 0 {
				return out, ErrInvalid
			}
			seenRows++
			if seenRows > m.Tables[table].Rows {
				return out, ErrInvalid
			}
			switch head[1] {
			case 'K':
				c.Known++
			case 'U':
				c.Unknown++
			case 'G':
				c.Global++
			case 'X':
				c.Unclassified++
			default:
				return out, ErrInvalid
			}
		default:
			return out, ErrInvalid
		}
		ph := sha256.New()
		remaining := int64(n)
		for remaining > 0 {
			if e = ctx.Err(); e != nil {
				return out, e
			}
			part := min(remaining, int64(len(buffer)))
			if _, e = io.ReadFull(reader, buffer[:part]); e != nil {
				return out, ErrInvalid
			}
			if head[0] == 'T' {
				ph.Write(buffer[:part])
			}
			remaining -= part
		}
		total += int64(n)
		if head[0] == 'T' && hex.EncodeToString(ph.Sum(nil)) != m.Tables[table].SchemaSHA256 {
			return out, ErrInvalid
		}
	}
	if table+1 != len(m.Tables) || table < 0 || seenRows != m.Tables[table].Rows || c != m.Counts || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return out, ErrInvalid
	}
	var finalVersion unix.Stat_t
	if unix.Fstat(int(f.Fd()), &finalVersion) != nil || version.Dev != finalVersion.Dev || version.Ino != finalVersion.Ino || version.Mode != finalVersion.Mode || version.Size != finalVersion.Size || version.Mtim != finalVersion.Mtim || version.Ctim != finalVersion.Ctim {
		return out, ErrInvalid
	}
	after, e := f.Stat()
	current, ce := dir.Lstat("facts.bin")
	if e != nil || ce != nil || !os.SameFile(before, after) || !os.SameFile(before, current) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return out, ErrInvalid
	}
	now, de := s.archives.Lstat(name)
	if de != nil || !os.SameFile(dirInfo, now) || now.Mode().Perm() != 0700 {
		return out, ErrInvalid
	}
	if e = s.check(); e != nil {
		return out, e
	}
	return receipt(m, raw), nil
}

// LookupAssets checks an exact live source binding without accepting more bytes.
// A pending intent remains an explicit maintenance blocker; it is never a grant
// to replay the stream or overwrite the failed attempt.
func (s *Store) LookupAssets(ctx context.Context, p sourceimport.AssetsPlan) (out Receipt, found bool, resultErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.check(); e != nil {
		return out, false, e
	}
	resultErr = p.WithArchiveBinding(ctx, func(b sourceimport.AssetsArchiveBinding) error {
		if !validBinding(b) {
			return ErrInvalid
		}
		key := sourceKey(b)
		if _, e := s.archives.Lstat(key); e == nil {
			var err error
			out, err = s.verify(ctx, key)
			if err != nil {
				return err
			}
			if out.Source != b.Source || out.Scope != b.Scope {
				return ErrInvalid
			}
			found = true
			return nil
		} else if !os.IsNotExist(e) {
			return e
		}
		intents, _, e := child(s.root, "intents")
		if e != nil {
			return e
		}
		defer intents.Close()
		if _, e = intents.Lstat(key + ".json"); e == nil {
			return ErrPending
		} else if !os.IsNotExist(e) {
			return e
		}
		return nil
	})
	return out, found, resultErr
}
