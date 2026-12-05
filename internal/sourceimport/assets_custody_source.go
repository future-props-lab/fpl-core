package sourceimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

type AssetsCustodySource struct{ state *assetsCustodySourceState }
type assetsCustodySourceState struct {
	mu          sync.RWMutex
	closed      bool
	cancel      context.CancelFunc
	ctx         context.Context
	plan        AssetsPlan
	root        string
	rootFile    *os.File
	rootVersion unix.Stat_t
	evidence    []*credentialsHeld
	modePolicy  string
}

func (AssetsCustodySource) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private original source capability")
}
func (AssetsCustodySource) MarshalJSON() ([]byte, error) { return nil, assetsInvalid() }

// BindCustodyOriginals explicitly binds the approved read request to a live
// private plan. It reuses the existing metadata reader/planner and opens only
// the root/three evidence files, never an original. No summary can create it.
func BindCustodyOriginals(ctx context.Context, p AssetsPlan, r AssetsReadRequest) (out AssetsCustodySource, resultErr error) {
	if p.state == nil || p.state.snapshot == nil || ctx.Err() != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, assetsInvalid()
	}
	policy, err := originalModePolicy(r.OriginalModePolicy)
	if err != nil {
		return out, err
	}
	d := p.state.snapshot.disk
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.verify() != nil {
		return out, assetsInvalid()
	}
	root, err := filepath.Abs(r.SnapshotRoot)
	if err != nil || root != filepath.Clean(r.SnapshotRoot) {
		return out, assetsInvalid()
	}
	rootFile, err := credentialsOpenPath(root)
	if err != nil {
		return out, assetsInvalid()
	}
	var rootVersion unix.Stat_t
	if unix.Fstat(int(rootFile.Fd()), &rootVersion) != nil || rootVersion.Mode&unix.S_IFMT != unix.S_IFDIR || (policy == AssetsOriginalModeStripWriteBitsV1 && rootVersion.Mode&0222 != 0) {
		rootFile.Close()
		return out, assetsInvalid()
	}
	transferred := false
	defer func() {
		if !transferred {
			rootFile.Close()
		}
	}()
	fresh, err := ReadAssetsSnapshot(ctx, r)
	if err != nil {
		return out, err
	}
	defer func() {
		if err := fresh.Close(); err != nil {
			resultErr = errors.Join(resultErr, err)
			out.Close()
			out = AssetsCustodySource{}
		}
	}()
	check, err := PlanAssetsImport(ctx, fresh, AssetsPlanRequest{OwnerID: p.state.owner})
	if err != nil || check.Summary().PlanSHA256 != p.state.summary.PlanSHA256 {
		return out, assetsInvalid()
	}
	child, cancel := context.WithCancel(context.Background())
	s := &assetsCustodySourceState{plan: p, root: root, ctx: child, cancel: cancel, rootFile: rootFile, rootVersion: rootVersion, modePolicy: policy}
	transferred = true
	good := false
	defer func() {
		if !good {
			s.close()
		}
	}()
	for _, e := range []AssetsFileEvidence{r.Manifest, r.Identity, r.Assets} {
		if e.Bytes <= 0 || e.Bytes == math.MaxInt64 {
			return out, assetsInvalid()
		}
		h, err := credentialsOpen(e, e.Bytes)
		if err != nil {
			return out, assetsInvalid()
		}
		s.evidence = append(s.evidence, h)
		if err = hashCustodyFD(ctx, h.file, e.Bytes, e.SHA256); err != nil || h.verify() != nil {
			return out, assetsInvalid()
		}
	}
	if r.Manifest.SHA256 != p.state.source.ManifestSHA256 || r.Identity.SHA256 != p.state.source.IdentitySHA256 || r.Assets.SHA256 != p.state.source.AssetsSHA256 || r.SourceRevision != p.state.source.Revision || s.verify() != nil || d.verify() != nil {
		return out, assetsInvalid()
	}
	good = true
	return AssetsCustodySource{state: s}, nil
}
func (s *assetsCustodySourceState) verify() error {
	if s.closed || s.ctx.Err() != nil || s.rootFile == nil {
		return assetsInvalid()
	}
	var st unix.Stat_t
	if unix.Fstat(int(s.rootFile.Fd()), &st) != nil || st.Dev != s.rootVersion.Dev || st.Ino != s.rootVersion.Ino || st.Mode != s.rootVersion.Mode || (s.modePolicy == AssetsOriginalModeStripWriteBitsV1 && !credentialsSameVersion(st, s.rootVersion)) {
		return assetsInvalid()
	}
	current, err := credentialsOpenPath(s.root)
	if err != nil {
		return assetsInvalid()
	}
	defer current.Close()
	if unix.Fstat(int(current.Fd()), &st) != nil || st.Dev != s.rootVersion.Dev || st.Ino != s.rootVersion.Ino || st.Mode != s.rootVersion.Mode || (s.modePolicy == AssetsOriginalModeStripWriteBitsV1 && !credentialsSameVersion(st, s.rootVersion)) {
		return assetsInvalid()
	}
	for i, h := range s.evidence {
		if h.verify() != nil || i > 0 && assetsNoJournal(h.path) != nil {
			return assetsInvalid()
		}
	}
	return nil
}
func (s *assetsCustodySourceState) close() error {
	s.cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	var err error
	for _, h := range s.evidence {
		err = errors.Join(err, h.file.Close())
	}
	if s.rootFile != nil {
		err = errors.Join(err, s.rootFile.Close())
	}
	return err
}
func (s AssetsCustodySource) Close() error {
	if s.state == nil {
		return nil
	}
	return s.state.close()
}
func hashCustodyFD(ctx context.Context, f *os.File, size int64, expected string) error {
	if size < 0 || size == math.MaxInt64 || !credentialsDigest(expected) {
		return assetsInvalid()
	}
	h := sha256.New()
	n, err := io.CopyBuffer(h, credentialsContextReader{ctx, io.NewSectionReader(f, 0, size+1)}, make([]byte, 64<<10))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || n != size || hex.EncodeToString(h.Sum(nil)) != expected {
		return assetsInvalid()
	}
	return nil
}

// Open relative to the held root. No string path lookup can redirect a later
// descendant after an ancestor swap. The final named path is independently
// checked against the FD before and after target delivery.
func (s *assetsCustodySourceState) openOriginal(relative string, e assetsManifestEntry) (*custodyOriginal, error) {
	if s.verify() != nil || e.Bytes <= 0 || e.Bytes == math.MaxInt64 {
		return nil, assetsInvalid()
	}
	file, dirs, err := custodyOpenRelativeMode(s.rootFile, relative, s.modePolicy == AssetsOriginalModeStripWriteBitsV1)
	if err != nil {
		return nil, err
	}
	held := &custodyOriginal{credentialsHeld: &credentialsHeld{file: file, path: filepath.Join(s.root, filepath.FromSlash(relative))}, directories: dirs}
	expected := e.Mode
	if s.modePolicy == AssetsOriginalModeStripWriteBitsV1 {
		expected &^= 0222
	}
	var st unix.Stat_t
	if unix.Fstat(int(file.Fd()), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size != e.Bytes || uint32(st.Mode)&0777 != expected {
		held.Close()
		return nil, assetsInvalid()
	}
	held.version = st
	if held.verify() != nil {
		held.Close()
		return nil, assetsInvalid()
	}
	return held, nil
}
func custodyOpenRelative(root *os.File, relative string) (*os.File, error) {
	file, _, err := custodyOpenRelativeMode(root, relative, false)
	return file, err
}
