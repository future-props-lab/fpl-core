package sourceassets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

var _ CoreOriginals = (*client.Client)(nil)

// These tests use the real private filesystem with a deliberately simulated
// Core SDK. Core's real custody/HTTP/SDK proof is owned by its provider tests.
type bindingFixture struct {
	mu      sync.Mutex
	binding Binding
}

func (f *bindingFixture) LookupSourceOriginal(ctx context.Context, owner, id string) (Binding, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return Binding{}, e
	}
	if f.binding.Owner != owner || f.binding.AssetID != id {
		return Binding{}, errors.New("no verified source binding")
	}
	return f.binding, nil
}

type originalFixture struct {
	mu            sync.Mutex
	metadata      protocol.SourceOriginal
	body          []byte
	mode          string
	after         func()
	onRead        func(int32)
	copies, reads atomic.Int32
}

func (f *originalFixture) SourceOriginal(ctx context.Context, session, id string, max int64) (protocol.SourceOriginal, error) {
	n := f.reads.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return protocol.SourceOriginal{}, e
	}
	if session == "" || id != f.metadata.AssetID || f.mode == "metadata-error" {
		return protocol.SourceOriginal{}, errors.New("Core original gate denied")
	}
	if f.onRead != nil {
		f.onRead(n)
	}
	return f.metadata, nil
}
func (f *originalFixture) CopySourceOriginal(ctx context.Context, session string, expected protocol.SourceOriginal, max int64, dst io.Writer) error {
	f.copies.Add(1)
	f.mu.Lock()
	body := append([]byte(nil), f.body...)
	mode, after := f.mode, f.after
	f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	switch mode {
	case "truncated":
		body = body[:len(body)-1]
	case "wrong-sha":
		body[0] ^= 1
	}
	_, err := dst.Write(body)
	if err != nil {
		return err
	}
	if after != nil {
		after()
	}
	if mode == "unknown-after-full" {
		return errors.New("Core copy acknowledgement unknown")
	}
	return nil
}

type resolverFixture struct {
	resolver *Resolver
	bindings *bindingFixture
	core     *originalFixture
	record   assets.Asset
	active   atomic.Bool
	root     string
	session  string
}

func makeResolverFixture(t *testing.T) *resolverFixture {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	body := bytes.Repeat([]byte("完整原件 UTF8 中文\n"), 65536)
	b := Binding{Schema: 1, Owner: "historical-owner", AssetID: uuid.NewString(), Application: "dsh-visual-workshop", Filename: "历史原件.txt", Kind: "text", MIME: "text/plain", ByteSize: int64(len(body)), SHA256: digest(body), SourceFingerprint: digest([]byte("verified immutable source receipt"))}
	b.Locator = "source-" + b.SourceFingerprint
	f := &resolverFixture{root: root, bindings: &bindingFixture{binding: b}, core: &originalFixture{metadata: b.metadata(), body: body}, record: assets.Asset{ID: b.AssetID, OwnerID: b.Owner, OriginalFilename: b.Filename, DisplayName: "展示名", Kind: b.Kind, MIMEType: b.MIME, ByteSize: b.ByteSize, StorageVersion: assets.ImportedStorageVersion, StorageKey: b.Locator}, session: "private-synthetic-user-session"}
	f.active.Store(true)
	fresh := func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !f.active.Load() {
			return errors.New("original authority revoked")
		}
		return nil
	}
	f.resolver, e = New(Config{Bindings: f.bindings, Core: f.core, CacheRoot: root, MaxBytes: 4 << 20, Subject: func(context.Context) (Subject, error) {
		return Subject{AccountID: "canonical-account", LegacyOwner: b.Owner, Application: b.Application, UserSession: f.session, Fresh: fresh}, nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func cacheFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func readOriginal(t *testing.T, f *resolverFixture, record assets.Asset) {
	t.Helper()
	file, e := f.resolver.OpenImported(context.Background(), record)
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	raw, e := io.ReadAll(file)
	if e != nil || !bytes.Equal(raw, f.core.body) {
		t.Fatal("original bytes differ", e)
	}
	info, e := file.Stat()
	if e != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("original FD must remain private", e)
	}
}

func TestResolverFullOriginalCacheFreshMetadataAndDisplayRevisionIndependence(t *testing.T) {
	f := makeResolverFixture(t)
	readOriginal(t, f, f.record)
	changed := f.record
	changed.DisplayName = "改名后展示"
	changed.Revision = 99
	readOriginal(t, f, changed)
	if f.core.copies.Load() != 1 || f.core.reads.Load() < 4 {
		t.Fatal("cache bypassed scope or repeated download", f.core.copies.Load(), f.core.reads.Load())
	}
	files := cacheFiles(t, f.root)
	if len(files) != 1 {
		t.Fatal("unexpected cache artifacts", files)
	}
	if strings.Contains(files[0], f.session) {
		t.Fatal("credential persisted in path")
	}
	for _, format := range []string{"%v", "%+v", "%#v"} {
		if strings.Contains(fmt.Sprintf(format, Subject{UserSession: f.session}), f.session) {
			t.Fatal("credential exposed through Format")
		}
		if strings.Contains(fmt.Sprintf(format, f.resolver), f.root) {
			t.Fatal("private cache path exposed through Format")
		}
	}
}

func TestResolverRejectsNoBindingForeignScopeAndPhysicalMetadataChanges(t *testing.T) {
	for _, kind := range []string{"storage-version", "owner", "id", "filename", "mime", "size", "storage-locator", "binding-fingerprint", "binding-kind", "application", "remote-metadata"} {
		t.Run(kind, func(t *testing.T) {
			f := makeResolverFixture(t)
			record := f.record
			switch kind {
			case "storage-version":
				record.StorageVersion = 2
			case "owner":
				record.OwnerID = "foreign"
			case "id":
				record.ID = uuid.NewString()
			case "filename":
				record.OriginalFilename = "其他.txt"
			case "mime":
				record.MIMEType = "image/png"
			case "size":
				record.ByteSize++
			case "storage-locator":
				record.StorageKey = "/private/not-an-authority"
			case "binding-fingerprint":
				f.bindings.binding.SourceFingerprint = strings.Repeat("0", 64)
			case "binding-kind":
				f.bindings.binding.Kind = "image"
			case "application":
				f.bindings.binding.Application = "dsh-video-editor"
			case "remote-metadata":
				f.core.metadata.Filename = "different-original.txt"
			}
			if file, e := f.resolver.OpenImported(context.Background(), record); e == nil || file != nil {
				t.Fatal("unverified physical scope accepted", kind)
			}
			if f.core.copies.Load() != 0 {
				t.Fatal("unverified binding started original copy")
			}
		})
	}
}

func TestResolverPartialWrongUnknownAndLateRevocationNeverPublishCache(t *testing.T) {
	for _, kind := range []string{"truncated", "wrong-sha", "unknown-after-full", "late-revoke", "late-binding"} {
		t.Run(kind, func(t *testing.T) {
			f := makeResolverFixture(t)
			f.core.mode = kind
			if kind == "late-revoke" {
				f.core.after = func() { f.active.Store(false) }
			}
			if kind == "late-binding" {
				f.core.after = func() {
					f.bindings.mu.Lock()
					f.bindings.binding.SourceFingerprint = strings.Repeat("0", 64)
					f.bindings.mu.Unlock()
				}
			}
			if file, e := f.resolver.OpenImported(context.Background(), f.record); e == nil || file != nil {
				t.Fatal("unconfirmed original accepted", kind)
			}
			if files := cacheFiles(t, f.root); len(files) != 0 {
				t.Fatal("unconfirmed copy published or temporary not safely removed", files)
			}
		})
	}
}

func TestResolverEightConcurrentOpensNeverReplaceWinnerAndCacheRemainsRevocable(t *testing.T) {
	f := makeResolverFixture(t)
	var group sync.WaitGroup
	for n := 0; n < 8; n++ {
		group.Add(1)
		go func() { defer group.Done(); readOriginal(t, f, f.record) }()
	}
	group.Wait()
	files := cacheFiles(t, f.root)
	if len(files) != 1 {
		t.Fatal("independent copies did not converge without replacement", files)
	}
	reads := f.core.reads.Load()
	f.active.Store(false)
	if file, e := f.resolver.OpenImported(context.Background(), f.record); e == nil || file != nil {
		t.Fatal("cache granted access after revocation")
	}
	if f.core.reads.Load() != reads {
		t.Fatal("revoked subject was sent to Core")
	}
	if files = cacheFiles(t, f.root); len(files) != 1 {
		t.Fatal("revocation deleted original cache facts")
	}
}

func TestResolverCorruptCacheAndSymlinkAreNeverOverwrittenOrUsed(t *testing.T) {
	for _, kind := range []string{"corrupt", "symlink", "mode"} {
		t.Run(kind, func(t *testing.T) {
			f := makeResolverFixture(t)
			readOriginal(t, f, f.record)
			files := cacheFiles(t, f.root)
			path := files[0]
			switch kind {
			case "corrupt":
				raw := append([]byte(nil), f.core.body...)
				raw[0] ^= 1
				if e := os.WriteFile(path, raw, 0600); e != nil {
					t.Fatal(e)
				}
			case "symlink":
				if e := os.Rename(path, path+".owned"); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(path+".owned", path); e != nil {
					t.Fatal(e)
				}
			case "mode":
				if e := os.Chmod(path, 0644); e != nil {
					t.Fatal(e)
				}
			}
			if file, e := f.resolver.OpenImported(context.Background(), f.record); e == nil || file != nil {
				t.Fatal("unsafe cache read")
			}
			if f.core.copies.Load() != 1 {
				t.Fatal("corrupt existing cache was automatically overwritten")
			}
		})
	}
}

func TestResolverFreshSessionCanReuseBytesOnlyAfterCoreGateAndCancellation(t *testing.T) {
	f := makeResolverFixture(t)
	readOriginal(t, f, f.record)
	f.session = "new-private-session"
	readOriginal(t, f, f.record)
	if f.core.copies.Load() != 1 {
		t.Fatal("session change unnecessarily became new original authority")
	}
	f.core.mode = "metadata-error"
	if file, e := f.resolver.OpenImported(context.Background(), f.record); e == nil || file != nil {
		t.Fatal("cache bypassed Core proof gate")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if file, e := f.resolver.OpenImported(ctx, f.record); !errors.Is(e, context.Canceled) || file != nil {
		t.Fatal("cancelled read", e)
	}
}

func TestResolverHeldFDRejectsSameSizeRewritesWithRestoredMtime(t *testing.T) {
	f := makeResolverFixture(t)
	readOriginal(t, f, f.record)
	path := cacheFiles(t, f.root)[0]
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// On the second metadata call of a cache hit, the full local SHA has already
	// passed. A changed ctime must still reject the FD despite restored mtime.
	target := f.core.reads.Load() + 2
	f.core.onRead = func(n int32) {
		if n != target {
			return
		}
		raw := append([]byte(nil), f.core.body...)
		raw[0] ^= 1
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Error(e)
		}
		if e := os.Chtimes(path, time.Now(), info.ModTime()); e != nil {
			t.Error(e)
		}
	}
	if file, e := f.resolver.OpenImported(context.Background(), f.record); e == nil || file != nil {
		t.Fatal("same-size rewrite with restored mtime granted old verified FD")
	}
}

func TestResolverRejectsMissingPublicPortsRootAndImplicitInitialization(t *testing.T) {
	f := makeResolverFixture(t)
	for _, kind := range []string{"missing-root", "public-root", "missing-bindings", "missing-core", "missing-subject", "zero-limit"} {
		t.Run(kind, func(t *testing.T) {
			config := f.resolver.config
			switch kind {
			case "missing-root":
				config.CacheRoot = filepath.Join(f.root, "must-not-be-created")
			case "public-root":
				root := t.TempDir()
				os.Chmod(root, 0755)
				config.CacheRoot = root
			case "missing-bindings":
				config.Bindings = nil
			case "missing-core":
				config.Core = nil
			case "missing-subject":
				config.Subject = nil
			case "zero-limit":
				config.MaxBytes = 0
			}
			if resolver, e := New(config); e == nil || resolver != nil {
				t.Fatal("missing explicit dependency accepted", kind)
			}
			if kind == "missing-root" {
				if _, e := os.Stat(config.CacheRoot); !os.IsNotExist(e) {
					t.Fatal("missing root was implicitly initialized", e)
				}
			}
		})
	}
}

func TestResolverReusesVisualV1CacheOnlyAfterCurrentCoreCheck(t *testing.T) {
	f := makeResolverFixture(t)
	const id = "e26a9842-ab52-4ced-b101-de1530204f00"
	f.bindings.binding.AssetID = id
	f.record.ID = id
	f.core.metadata.AssetID = id

	// Generated by Visual's original resolver with the fixture above. Recompute
	// neither the directory nor the binding digest with the implementation under test.
	path := filepath.Join(f.root,
		"app-93d467dd7e8f4882f3f274da49469c34836d28df2dace3112135b528011e13cc",
		"owner-5fbbb2a7edf2825fc27a06e7474d8f4384c711314ba87f729aec2d1ff24b10ce",
		"asset-94d536efa893d5e0d1b98dd7335f99b988cff0f4a2262d3e7d59b9db9bc89f49",
		"original-f79722a2d4302cfaeb20e0db47ac93eeeb08256a3965e4ed5540070152c041a1")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, f.core.body, 0600); err != nil {
		t.Fatal(err)
	}

	readOriginal(t, f, f.record)
	if f.core.copies.Load() != 0 || f.core.reads.Load() < 2 {
		t.Fatal("existing Visual cache must be reauthorized without copying")
	}
	f.core.mode = "metadata-error"
	if file, err := f.resolver.OpenImported(t.Context(), f.record); err == nil || file != nil {
		t.Fatal("cached original bypassed revoked Core access")
	}
}
