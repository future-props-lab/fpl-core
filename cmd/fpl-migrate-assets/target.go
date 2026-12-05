package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/sourcearchive"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const targetMarker = "migration-assets-target.json"
const targetLock = ".migration-assets.lock"

type marker struct {
	Version  int                                  `json:"version"`
	Service  string                               `json:"service"`
	Instance string                               `json:"instance"`
	Source   sourceimport.AssetsSourceFingerprint `json:"source"`
}

func decodeMarker(raw []byte) (marker, error) {
	var out marker
	m, e := object(raw, "version", "service", "instance", "source")
	if e != nil {
		return out, fail("target_invalid")
	}
	version, e := integer(m["version"])
	if e != nil || version != 1 {
		return out, fail("target_invalid")
	}
	out.Version = 1
	out.Service, e = text(m["service"])
	if e != nil || out.Service != "fpl-migrate-assets" {
		return out, fail("target_invalid")
	}
	out.Instance, e = text(m["instance"])
	id, pe := uuid.Parse(out.Instance)
	if e != nil || pe != nil || id.String() != out.Instance || id == uuid.Nil {
		return out, fail("target_invalid")
	}
	s, e := object(m["source"], "source_revision", "manifest_sha256", "identity_sha256", "assets_sha256")
	if e != nil {
		return out, fail("target_invalid")
	}
	pointers := map[string]*string{"source_revision": &out.Source.Revision, "manifest_sha256": &out.Source.ManifestSHA256, "identity_sha256": &out.Source.IdentitySHA256, "assets_sha256": &out.Source.AssetsSHA256}
	for name, pointer := range pointers {
		value, e := text(s[name])
		n := 32
		if name == "source_revision" {
			n = 20
		}
		if e != nil || !validSHA(value, n) {
			return marker{}, fail("target_invalid")
		}
		*pointer = value
	}
	return out, nil
}
func syncDirectory(root *os.Root) error {
	f, e := root.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func writeExclusive(ctx context.Context, root *os.Root, name string, raw []byte) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	f, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if _, e = f.Write(raw); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	return syncDirectory(root)
}
func initializeTarget(ctx context.Context, path string, plan sourceimport.AssetsPlan) error {
	parent := filepath.Dir(path)
	if e := existingDirectory(parent, true); e != nil {
		return e
	}
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		return fail("target_exists")
	}
	parentInfo, e := os.Stat(parent)
	if e != nil {
		return fail("target_invalid")
	}
	root, e := os.OpenRoot(parent)
	if e != nil {
		return fail("target_invalid")
	}
	defer root.Close()
	held, e := root.Stat(".")
	if e != nil || !os.SameFile(parentInfo, held) {
		return fail("target_invalid")
	}
	stage := ".fpl-migrate-assets-init-" + uuid.NewString()
	if e = root.Mkdir(stage, 0700); e != nil {
		return fail("target_invalid")
	}
	prepared, e := root.OpenRoot(stage)
	if e != nil {
		return fail("target_invalid")
	}
	defer prepared.Close()
	checkParent := func() error {
		now, e := os.Lstat(parent)
		if e != nil || !os.SameFile(parentInfo, now) || now.Mode().Perm() != 0700 {
			return fail("target_invalid")
		}
		return ctx.Err()
	}
	if e = checkParent(); e != nil {
		return e
	}
	stagePath := filepath.Join(parent, stage)
	archive, e := sourcearchive.Initialize(ctx, filepath.Join(stagePath, "facts"))
	if e != nil {
		return e
	}
	if e = archive.Close(); e != nil {
		return e
	}
	if e = checkParent(); e != nil {
		return e
	}
	originals, e := custody.Initialize(ctx, filepath.Join(stagePath, "custody"))
	if e != nil {
		return e
	}
	if e = originals.Close(); e != nil {
		return e
	}
	if e = writeExclusive(ctx, prepared, targetLock, nil); e != nil {
		return e
	}
	// The marker binds a verified complete-source identity, never an account
	// activation or grant. Failed preparation is retained in its private stage.
	e = plan.WithArchiveBinding(ctx, func(binding sourceimport.AssetsArchiveBinding) error {
		raw, e := json.Marshal(marker{1, "fpl-migrate-assets", uuid.NewString(), binding.Source})
		if e != nil {
			return e
		}
		if e = writeExclusive(ctx, prepared, targetMarker, raw); e != nil {
			return e
		}
		if e = checkParent(); e != nil {
			return e
		}
		return privatefile.PublishDirectory(stagePath, path)
	})
	if e != nil {
		return e
	}
	if e = checkParent(); e != nil {
		return e
	}
	opened, e := openTarget(ctx, path, plan.Summary().Source)
	if e != nil {
		return e
	}
	return opened.close()
}

type components struct {
	path      string
	root      *os.Root
	rootInfo  os.FileInfo
	childInfo map[string]os.FileInfo
	marker    marker
	lock      *lifecycle.Lock
	archive   *sourcearchive.Store
	custody   *custody.Store
}

func (c *components) check() error {
	now, e := os.Lstat(c.path)
	if e != nil || !os.SameFile(c.rootInfo, now) || now.Mode().Perm() != 0700 {
		return fail("target_invalid")
	}
	f, e := c.root.Open(".")
	if e != nil {
		return fail("target_invalid")
	}
	names, e := f.Readdirnames(-1)
	f.Close()
	if e != nil {
		return fail("target_invalid")
	}
	slices.Sort(names)
	expected := []string{targetLock, "custody", "facts", targetMarker}
	slices.Sort(expected)
	if !slices.Equal(names, expected) {
		return fail("target_invalid")
	}
	for name, info := range c.childInfo {
		now, e := c.root.Lstat(name)
		if e != nil || !os.SameFile(info, now) || !now.IsDir() || now.Mode().Perm() != 0700 {
			return fail("target_invalid")
		}
	}
	raw, e := readPrivate(context.Background(), filepath.Join(c.path, targetMarker), 8192)
	if e != nil {
		return fail("target_invalid")
	}
	m, e := decodeMarker(raw)
	if e != nil || m != c.marker {
		return fail("target_invalid")
	}
	return nil
}
func openTarget(ctx context.Context, path string, source sourceimport.AssetsSourceFingerprint) (*components, error) {
	return openTargetMode(ctx, path, source, false)
}
func openTargetMode(ctx context.Context, path string, source sourceimport.AssetsSourceFingerprint, upgrade bool) (out *components, resultErr error) {
	if e := existingDirectory(path, true); e != nil {
		return nil, fail("target_invalid")
	}
	raw, e := readPrivate(ctx, filepath.Join(path, targetMarker), 8192)
	if e != nil {
		return nil, fail("target_invalid")
	}
	m, e := decodeMarker(raw)
	if e != nil || m.Source != source {
		return nil, fail("target_invalid")
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		return nil, fail("target_invalid")
	}
	info, e := root.Stat(".")
	if e != nil {
		root.Close()
		return nil, fail("target_invalid")
	}
	c := &components{path: path, root: root, rootInfo: info, childInfo: map[string]os.FileInfo{}, marker: m}
	good := false
	defer func() {
		if !good {
			c.close()
		}
	}()
	for _, name := range []string{"facts", "custody"} {
		info, e := root.Lstat(name)
		if e != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			return nil, fail("target_invalid")
		}
		c.childInfo[name] = info
	}
	lockFile, e := root.OpenFile(targetLock, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, fail("target_invalid")
	}
	li, e := lockFile.Stat()
	lockFile.Close()
	if e != nil || !li.Mode().IsRegular() || li.Mode().Perm() != 0600 || li.Size() != 0 {
		return nil, fail("target_invalid")
	}
	if e = c.check(); e != nil {
		return nil, e
	}
	c.lock, e = lifecycle.AcquireNamed(path, targetLock)
	if e != nil {
		return nil, fail("target_invalid")
	}
	c.archive, e = sourcearchive.Open(ctx, filepath.Join(path, "facts"))
	if e != nil {
		return nil, fail("target_invalid")
	}
	if upgrade {
		if e = custody.Upgrade(ctx, filepath.Join(path, "custody")); e != nil {
			return nil, fail("target_invalid")
		}
	}
	c.custody, e = custody.Open(ctx, filepath.Join(path, "custody"))
	if e != nil {
		return nil, fail("target_invalid")
	}
	if e = c.check(); e != nil {
		return nil, e
	}
	good = true
	return c, nil
}
func (c *components) close() error {
	if c == nil {
		return nil
	}
	var e error
	if c.custody != nil {
		e = errors.Join(e, c.custody.Close())
	}
	if c.archive != nil {
		e = errors.Join(e, c.archive.Close())
	}
	if c.lock != nil {
		e = errors.Join(e, c.lock.Close())
	}
	if c.root != nil {
		e = errors.Join(e, c.root.Close())
	}
	return e
}
