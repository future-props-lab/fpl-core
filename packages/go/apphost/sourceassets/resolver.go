// Adapted from Visual's verified original-import implementation; Core owns this shared component.
// Package sourceassets resolves only explicitly imported original bindings.
// Private cache bytes convey no grant and are checked on every authorized open.
package sourceassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// Binding is the schema-1 physical descriptor. Field names and order are part
// of canonical receipt JSON and the cache key. Changing them requires a new schema.
type Binding struct {
	Schema                                                                                int
	Owner, AssetID, Application, Locator, Filename, Kind, MIME, SHA256, SourceFingerprint string
	ByteSize                                                                              int64
}

type SourceBindings interface {
	LookupSourceOriginal(context.Context, string, string) (Binding, error)
}

type CoreOriginals interface {
	SourceOriginal(context.Context, string, string, int64) (protocol.SourceOriginal, error)
	CopySourceOriginal(context.Context, string, protocol.SourceOriginal, int64, io.Writer) error
}

// Subject is trusted service context, never an HTTP payload or persisted job.
// UserSession is the original browser/plugin user credential, not an app token.
type Subject struct {
	AccountID, LegacyOwner, Application string
	UserSession                         string                      `json:"-"`
	Fresh                               func(context.Context) error `json:"-"`
}

func (Subject) Format(f fmt.State, _ rune) {
	io.WriteString(f, "Subject(private authority)")
}

type SubjectProvider func(context.Context) (Subject, error)

type Config struct {
	Bindings  SourceBindings
	Core      CoreOriginals
	Subject   SubjectProvider
	CacheRoot string
	MaxBytes  int64
}

type Resolver struct{ config Config }

var _ assets.ImportedOriginals = (*Resolver)(nil)

func (*Resolver) Format(f fmt.State, _ rune) {
	io.WriteString(f, "Resolver(private cache)")
}

func New(config Config) (*Resolver, error) {
	if config.Bindings == nil || config.Core == nil || config.Subject == nil || config.MaxBytes <= 0 || config.MaxBytes == math.MaxInt64 || config.CacheRoot == "" {
		return nil, unavailable()
	}
	root, err := privatefile.CheckRoot(config.CacheRoot)
	if err != nil {
		return nil, err
	}
	config.CacheRoot = root
	return &Resolver{config}, nil
}

func unavailable() error {
	return fault.New(503, "imported_original_unavailable", "迁入原件读取端口未确认")
}
func conflict() error {
	return fault.New(409, "imported_original_conflict", "迁入原件绑定或缓存字节已变化")
}
func digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func validHash(value string) bool {
	raw, e := hex.DecodeString(value)
	return e == nil && len(raw) == 32 && hex.EncodeToString(raw) == value
}

// Validate checks the immutable physical binding only. Display name, metadata
// revision, folder and current project selection are not physical versions.
func (b Binding) Validate(record assets.Asset, subject Subject, maxBytes int64) error {
	if b.Schema != 1 || record.StorageVersion != assets.ImportedStorageVersion || b.Owner == "" || b.Owner != record.OwnerID || b.Owner != subject.LegacyOwner || b.AssetID != record.ID || !validApplication(b.Application) || b.Application != subject.Application || subject.AccountID == "" || subject.UserSession == "" || subject.Fresh == nil ||
		!validHash(b.SourceFingerprint) || b.Locator != "source-"+b.SourceFingerprint || b.Locator != record.StorageKey || !validHash(b.SHA256) ||
		b.Filename != record.OriginalFilename || b.Kind != record.Kind || b.Kind == "" || b.MIME != record.MIMEType || b.ByteSize != record.ByteSize {
		return conflict()
	}
	return b.metadata().Validate(b.Application, b.AssetID, maxBytes)
}
func (b Binding) metadata() protocol.SourceOriginal {
	return protocol.SourceOriginal{Schema: 1, AssetID: b.AssetID, ApplicationID: b.Application, Filename: b.Filename, MIME: b.MIME, ByteSize: b.ByteSize, SHA256: b.SHA256, ResourceKind: protocol.SourceOriginalKind, Mode: "historical"}
}

func (r *Resolver) check(ctx context.Context, subject Subject, record assets.Asset, expected Binding) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := subject.Fresh(ctx); err != nil {
		return err
	}
	actual, err := r.config.Bindings.LookupSourceOriginal(ctx, record.OwnerID, record.ID)
	if err != nil {
		return err
	}
	if actual != expected || actual.Validate(record, subject, r.config.MaxBytes) != nil {
		return conflict()
	}
	m, e := r.config.Core.SourceOriginal(ctx, subject.UserSession, record.ID, r.config.MaxBytes)
	if e != nil {
		return e
	}
	if m != expected.metadata() {
		return conflict()
	}
	return subject.Fresh(ctx)
}

func (r *Resolver) OpenImported(ctx context.Context, record assets.Asset) (*os.File, error) {
	if r == nil || record.StorageVersion != assets.ImportedStorageVersion {
		return nil, unavailable()
	}
	subject, err := r.config.Subject(ctx)
	if err != nil {
		return nil, err
	}
	if subject.Fresh == nil {
		return nil, unavailable()
	}
	if err = subject.Fresh(ctx); err != nil {
		return nil, err
	}
	binding, err := r.config.Bindings.LookupSourceOriginal(ctx, record.OwnerID, record.ID)
	if err != nil {
		return nil, err
	}
	if err = binding.Validate(record, subject, r.config.MaxBytes); err != nil {
		return nil, err
	}
	if err = r.check(ctx, subject, record, binding); err != nil {
		return nil, err
	}
	// Scope components and the complete binding are hashes, never storage paths
	// supplied by an asset, HTTP request, historical placement or Core response.
	relative := filepath.Join("app-"+digest([]byte(subject.Application)), "owner-"+digest([]byte(subject.AccountID+"\x00"+binding.Owner)), "asset-"+digest([]byte(binding.AssetID)))
	directory, err := privatefile.OpenDirectory(r.config.CacheRoot, relative, true)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	if _, err = privatefile.CheckRoot(filepath.Join(r.config.CacheRoot, relative)); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(binding)
	name := "original-" + digest(raw)
	file, err := directory.Open(name, r.config.MaxBytes)
	if err == nil {
		return r.finish(ctx, subject, record, binding, file)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err = r.prepare(ctx, directory, name, subject, record, binding); err != nil {
		return nil, err
	}
	file, err = directory.Open(name, r.config.MaxBytes)
	if err != nil {
		return nil, err
	}
	return r.finish(ctx, subject, record, binding, file)
}

func (r *Resolver) finish(ctx context.Context, subject Subject, record assets.Asset, binding Binding, file *os.File) (*os.File, error) {
	if err := verify(ctx, file, binding); err != nil {
		file.Close()
		return nil, err
	}
	before, err := file.Stat()
	if err == nil {
		err = r.check(ctx, subject, record, binding)
	}
	after, statErr := file.Stat()
	if err == nil {
		err = statErr
	}
	if err == nil && !mediarender.SameOriginalVersion(before, after) {
		err = conflict()
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

var existingWinner = errors.New("another verified original already occupies the cache key")

func (r *Resolver) prepare(ctx context.Context, directory *privatefile.Directory, name string, subject Subject, record assets.Asset, binding Binding) error {
	copyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		e := r.config.Core.CopySourceOriginal(copyCtx, subject.UserSession, binding.metadata(), r.config.MaxBytes, writer)
		writer.CloseWithError(e)
		done <- e
	}()
	hash := sha256.New()
	count := &countedReader{Reader: io.TeeReader(reader, hash)}
	_, err := directory.Replace(copyCtx, name, count, binding.ByteSize, func(prior *os.File) error {
		if count.n != binding.ByteSize || hex.EncodeToString(hash.Sum(nil)) != binding.SHA256 {
			return conflict()
		}
		if e := r.check(copyCtx, subject, record, binding); e != nil {
			return e
		}
		if prior != nil {
			if e := verify(copyCtx, prior, binding); e != nil {
				return e
			}
			return existingWinner
		}
		return nil
	})
	reader.CloseWithError(err)
	cancel()
	copyErr := <-done
	if err != nil && !errors.Is(err, existingWinner) {
		return err
	}
	if copyErr != nil {
		return copyErr
	}
	return nil
}

type countedReader struct {
	io.Reader
	n int64
}

func (r *countedReader) Read(p []byte) (int, error) {
	n, e := r.Reader.Read(p)
	r.n += int64(n)
	return n, e
}

func verify(ctx context.Context, file *os.File, b Binding) error {
	before, err := file.Stat()
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 || before.Size() != b.ByteSize {
		return conflict()
	}
	hash := sha256.New()
	buffer := make([]byte, 1<<20)
	reader := io.NewSectionReader(file, 0, b.ByteSize)
	var total int64
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		n, e := reader.Read(buffer)
		if n > 0 {
			hash.Write(buffer[:n])
			total += int64(n)
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if total != b.ByteSize || hex.EncodeToString(hash.Sum(nil)) != b.SHA256 || !mediarender.SameOriginalVersion(before, after) {
		return conflict()
	}
	return ctx.Err()
}
