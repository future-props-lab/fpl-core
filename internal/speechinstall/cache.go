package speechinstall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const maxDependencyCacheBytes int64 = 8 << 30

// DependencyCache is a read-only, full-hashed approved offline input. Its
// inventory fingerprint must come from the owner's approved input manifest;
// it is compared to actual bytes, not accepted as a claimed attestation.
// uv still proves completeness by successfully resolving the fixed locks with
// --offline. This handle alone never means dependencies or a model are ready.
type DependencyCache struct {
	path     string
	root     *os.Root
	info     os.FileInfo
	tree     capturedTree
	once     sync.Once
	closed   atomic.Bool
	closeErr error
}

func (*DependencyCache) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private approved dependency cache>")
}
func (*DependencyCache) MarshalJSON() ([]byte, error) {
	return nil, problem("private_dependency_cache")
}
func OpenDependencyCache(ctx context.Context, rootPath, approvedInventorySHA256 string, scope Scope) (*DependencyCache, error) {
	if !validSHA(approvedInventorySHA256) {
		return nil, problem("install_cache_approval_missing")
	}
	canonical, e := privatefile.CheckRoot(rootPath)
	if e != nil || canonical != rootPath {
		return nil, problem("install_cache_root_invalid")
	}
	root, e := os.OpenRoot(rootPath)
	if e != nil {
		return nil, problem("install_cache_root_invalid")
	}
	accepted := false
	defer func() {
		if !accepted {
			root.Close()
		}
	}()
	info, e := root.Stat(".")
	if e != nil {
		return nil, problem("install_cache_root_invalid")
	}
	tree, e := inventoryTree(ctx, root, rootPath, []string{"."}, maxDependencyCacheBytes, scope)
	if e != nil {
		return nil, e
	}
	if tree.inventory.SHA256 != approvedInventorySHA256 || tree.inventory.Bytes == 0 {
		return nil, problem("install_cache_integrity")
	}
	for _, f := range tree.inventory.Entries {
		if f.Kind == "symlink" && filepath.IsAbs(f.Link) {
			return nil, problem("install_cache_not_portable")
		}
	}
	c := &DependencyCache{path: rootPath, root: root, info: info, tree: tree}
	if e = c.check(ctx, scope); e != nil {
		return nil, e
	}
	accepted = true
	return c, nil
}
func (c *DependencyCache) Close() error {
	if c == nil {
		return nil
	}
	c.once.Do(func() {
		c.closed.Store(true)
		if c.root != nil {
			c.closeErr = c.root.Close()
		}
	})
	return c.closeErr
}
func (c *DependencyCache) check(ctx context.Context, scope Scope) error {
	if c == nil {
		return problem("install_cache_missing")
	}
	if c.closed.Load() || c.root == nil {
		return problem("install_cache_closed")
	}
	if e := check(ctx, scope); e != nil {
		return e
	}
	canonical, e := privatefile.CheckRoot(c.path)
	named, ne := os.Lstat(c.path)
	held, he := c.root.Stat(".")
	if e != nil || ne != nil || he != nil || canonical != c.path || !os.SameFile(c.info, named) || !os.SameFile(c.info, held) {
		return problem("install_cache_changed")
	}
	return checkTreeVersions(ctx, c.root, c.path, c.tree, scope)
}
func (o *Operation) copyCache(ctx context.Context, c *DependencyCache, scope Scope) (string, error) {
	if e := c.check(ctx, scope); e != nil {
		return "", e
	}
	return o.copyBoundTree(ctx, c.root, c.tree, "dependency-cache", func(cctx context.Context) error { return c.check(cctx, scope) }, scope)
}
func (o *Operation) copyBoundTree(ctx context.Context, source *os.Root, tree capturedTree, destination string, checkSource func(context.Context) error, scope Scope) (string, error) {
	if e := checkSource(ctx); e != nil {
		return "", e
	}
	if e := o.check(); e != nil {
		return "", e
	}
	if e := o.root.Mkdir(destination, 0700); e != nil {
		return "", problem("install_copy_exists")
	}
	target, e := o.root.OpenRoot(destination)
	if e != nil {
		return "", problem("install_copy_unconfirmed")
	}
	defer target.Close()
	// Callbacks run without a source lock and may revoke/close its capability.
	for _, item := range tree.inventory.Entries {
		if e = check(ctx, scope); e != nil {
			return "", e
		}
		if item.Path == "." {
			continue
		}
		switch item.Kind {
		case "directory":
			e = target.Mkdir(item.Path, 0700)
		case "symlink":
			e = target.Symlink(item.Link, item.Path)
		case "file":
			var input, output *os.File
			input, e = source.Open(item.Path)
			if e != nil {
				return "", problem("install_copy_changed")
			}
			mode := os.FileMode(0600)
			if item.Mode&0111 != 0 {
				mode = 0700
			}
			output, e = target.OpenFile(item.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if e != nil {
				input.Close()
				return "", problem("install_copy_unconfirmed")
			}
			before, be := input.Stat()
			digest, ce := copyHash(ctx, io.NewSectionReader(input, 0, item.Bytes), output, item.Bytes, scope)
			after, ae := input.Stat()
			se := output.Sync()
			e = errors.Join(output.Close(), input.Close(), be, ce, ae, se)
			if e == nil && (!sameVersion(before, after) || !sameVersion(before, tree.versions[item.Path]) || digest != item.SHA256) {
				e = problem("install_copy_changed")
			}
		default:
			e = problem("install_copy_type")
		}
		if e != nil {
			return "", problem("install_copy_unconfirmed")
		}
	}
	if e = checkSource(ctx); e != nil {
		return "", e
	}
	if e = syncTreeDirectories(target, tree.inventory); e != nil {
		return "", e
	}
	if e = syncRoot(o.root); e != nil {
		return "", e
	}
	return tree.inventory.SHA256, nil
}
func syncTreeDirectories(root *os.Root, inventory fileInventory) error {
	for i := len(inventory.Entries) - 1; i >= 0; i-- {
		item := inventory.Entries[i]
		if item.Kind != "directory" {
			continue
		}
		f, e := root.Open(item.Path)
		if e != nil {
			return problem("install_sync_unconfirmed")
		}
		e = errors.Join(f.Sync(), f.Close())
		if e != nil {
			return problem("install_sync_unconfirmed")
		}
	}
	return syncRoot(root)
}

// fixedEnvironment deliberately contains no os.Environ, host home, proxy,
// credentials, uv/pip configuration or implicit Python download permission.
func fixedEnvironment(base string, policy DependencyPolicy) []string {
	env := []string{"PATH=" + filepath.Join(base, "environment", "bin") + ":/usr/bin:/bin", "LANG=en_US.UTF-8", "HOME=" + filepath.Join(base, "maintenance-home"), "TMPDIR=" + filepath.Join(base, "maintenance-tmp"), "XDG_CACHE_HOME=" + filepath.Join(base, "maintenance-cache"), "HF_HOME=" + filepath.Join(base, "maintenance-cache", "huggingface"), "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "PYTHONNOUSERSITE=1", "PYTHONDONTWRITEBYTECODE=1", "PIP_CONFIG_FILE=/dev/null", "UV_NO_CONFIG=1", "UV_PYTHON_DOWNLOADS=never", "UV_CACHE_DIR=" + filepath.Join(base, "dependency-cache"), "UV_LINK_MODE=copy", "UV_NO_COMPILE_BYTECODE=1", "UV_INDEX_URL=https://pypi.org/simple", "PIP_INDEX_URL=https://pypi.org/simple"}
	if policy == ApprovedOfflineCache {
		env = append(env, "UV_OFFLINE=1")
	}
	return env
}
func privateRelative(v string) bool {
	n, e := tarName(v)
	return e == nil && n != "" && n == v && !strings.Contains(v, "\\")
}
