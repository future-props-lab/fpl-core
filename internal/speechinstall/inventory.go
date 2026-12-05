package speechinstall

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const maxInstalledEntries = 200000
const maxInventoryBytes = 32 << 20

type installedFile struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Mode   uint32 `json:"mode"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256,omitempty"`
	Link   string `json:"link,omitempty"`
}
type fileInventory struct {
	Entries []installedFile `json:"entries"`
	SHA256  string          `json:"sha256"`
	Bytes   int64           `json:"bytes"`
}
type capturedTree struct {
	inventory fileInventory
	versions  map[string]os.FileInfo
}

// inventoryTree never executes code. Links may only resolve inside the owning
// generation, including uv's absolute venv link to its own pinned interpreter.
func inventoryTree(ctx context.Context, root *os.Root, absolute string, prefixes []string, limit int64, scope Scope) (capturedTree, error) {
	result := capturedTree{versions: map[string]os.FileInfo{}}
	if limit <= 0 || len(prefixes) == 0 || len(prefixes) > 32 {
		return result, problem("install_inventory_capacity")
	}
	queue := append([]string(nil), prefixes...)
	seen := map[string]bool{}
	folded := map[string]string{}
	names := 0
	for len(queue) > 0 {
		relative := queue[0]
		queue = queue[1:]
		if relative != "." {
			canonical, e := tarName(relative)
			if e != nil || canonical != relative || relative == "" {
				return result, problem("install_inventory_path")
			}
		}
		if seen[relative] {
			return result, problem("install_inventory_duplicate")
		}
		seen[relative] = true
		if prior, ok := folded[archiveFold(relative)]; ok && prior != relative {
			return result, problem("install_inventory_alias")
		}
		folded[archiveFold(relative)] = relative
		names += len(relative)
		if len(seen) > maxInstalledEntries || names > maxTarNames {
			return result, problem("install_inventory_capacity")
		}
		if e := check(ctx, scope); e != nil {
			return result, e
		}
		info, e := root.Lstat(relative)
		if e != nil {
			return result, problem("install_inventory_changed")
		}
		item := installedFile{Path: relative, Mode: uint32(info.Mode().Perm())}
		result.versions[relative] = info
		switch {
		case info.IsDir():
			item.Kind = "directory"
			dir, e := root.Open(relative)
			if e != nil {
				return result, problem("install_inventory_changed")
			}
			held, e := dir.Stat()
			if e != nil || !os.SameFile(held, info) {
				dir.Close()
				return result, problem("install_inventory_changed")
			}
			for {
				entries, e := dir.ReadDir(128)
				for _, child := range entries {
					queue = append(queue, path.Join(relative, child.Name()))
					if len(queue)+len(seen) > maxInstalledEntries {
						dir.Close()
						return result, problem("install_inventory_capacity")
					}
				}
				if e == io.EOF {
					break
				}
				if e != nil {
					dir.Close()
					return result, problem("install_inventory_changed")
				}
				if e = check(ctx, scope); e != nil {
					dir.Close()
					return result, e
				}
			}
			dir.Close()
		case info.Mode().IsRegular():
			item.Kind = "file"
			item.Bytes = info.Size()
			if item.Bytes < 0 || item.Bytes > limit-result.inventory.Bytes {
				return result, problem("install_inventory_capacity")
			}
			result.inventory.Bytes += item.Bytes
			f, e := root.Open(relative)
			if e != nil {
				return result, problem("install_inventory_changed")
			}
			held, e := f.Stat()
			digest, ce := copyHash(ctx, io.NewSectionReader(f, 0, item.Bytes), io.Discard, item.Bytes, scope)
			after, ae := f.Stat()
			f.Close()
			if e != nil || ce != nil || ae != nil || !sameVersion(info, held) || !sameVersion(held, after) {
				return result, problem("install_inventory_changed")
			}
			item.SHA256 = digest
		case info.Mode()&os.ModeSymlink != 0:
			item.Kind = "symlink"
			item.Link, e = root.Readlink(relative)
			if e != nil || !withinLink(absolute, relative, item.Link) {
				return result, problem("install_inventory_link")
			}
			resolved, e := filepath.EvalSymlinks(filepath.Join(absolute, filepath.FromSlash(relative)))
			if e != nil || !inside(absolute, resolved) {
				return result, problem("install_inventory_link")
			}
		default:
			return result, problem("install_inventory_type")
		}
		result.inventory.Entries = append(result.inventory.Entries, item)
	}
	sort.Slice(result.inventory.Entries, func(i, j int) bool { return result.inventory.Entries[i].Path < result.inventory.Entries[j].Path })
	raw, e := json.Marshal(result.inventory.Entries)
	if e != nil || len(raw) > maxInventoryBytes {
		return result, problem("install_inventory_capacity")
	}
	result.inventory.SHA256 = sha(raw)
	if e = checkTreeVersions(ctx, root, absolute, result, scope); e != nil {
		return result, e
	}
	return result, nil
}
func inside(root, value string) bool {
	relative, e := filepath.Rel(root, value)
	return e == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}
func withinLink(root, relative, target string) bool {
	if target == "" || strings.ContainsRune(target, 0) {
		return false
	}
	absolute := target
	if !filepath.IsAbs(target) {
		absolute = filepath.Join(root, filepath.Dir(filepath.FromSlash(relative)), target)
	}
	return inside(root, absolute)
}

// checkTreeVersions rechecks every known file and name without rereading its
// content. Initial full hashes and unchanged inode/ctime/mtime/size bind this
// bounded cache; unknown files and links are not ignored as harmless caches.
func checkTreeVersions(ctx context.Context, root *os.Root, absolute string, tree capturedTree, scope Scope) error {
	if tree.inventory.SHA256 == "" || len(tree.versions) == 0 {
		return problem("install_inventory_missing")
	}
	expected := map[string]installedFile{}
	directories := []string{}
	for _, item := range tree.inventory.Entries {
		expected[item.Path] = item
	}
	for _, item := range tree.inventory.Entries {
		if item.Kind == "directory" {
			directories = append(directories, item.Path)
		}
		if e := check(ctx, scope); e != nil {
			return e
		}
		info, e := root.Lstat(item.Path)
		before := tree.versions[item.Path]
		if e != nil || before == nil || !os.SameFile(info, before) || info.Mode() != before.Mode() || !info.ModTime().Equal(before.ModTime()) || info.Size() != before.Size() {
			return problem("install_inventory_changed")
		}
		switch item.Kind {
		case "file":
			if !sameVersion(before, info) {
				return problem("install_inventory_changed")
			}
		case "symlink":
			target, e := root.Readlink(item.Path)
			if e != nil || target != item.Link || !withinLink(absolute, item.Path, target) {
				return problem("install_inventory_changed")
			}
			resolved, e := filepath.EvalSymlinks(filepath.Join(absolute, filepath.FromSlash(item.Path)))
			if e != nil || !inside(absolute, resolved) {
				return problem("install_inventory_changed")
			}
			relative, e := filepath.Rel(absolute, resolved)
			if e != nil {
				return problem("install_inventory_link")
			}
			if _, ok := expected[filepath.ToSlash(relative)]; !ok {
				return problem("install_inventory_untracked_link")
			}
		}
	}
	for _, directory := range directories {
		dir, e := root.Open(directory)
		if e != nil {
			return problem("install_inventory_changed")
		}
		for {
			entries, e := dir.ReadDir(128)
			for _, entry := range entries {
				if _, ok := expected[path.Join(directory, entry.Name())]; !ok {
					dir.Close()
					return problem("install_inventory_unknown_files")
				}
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				dir.Close()
				return problem("install_inventory_changed")
			}
			if e = check(ctx, scope); e != nil {
				dir.Close()
				return e
			}
		}
		dir.Close()
	}
	return nil
}
