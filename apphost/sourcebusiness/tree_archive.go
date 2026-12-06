package sourcebusiness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// TreeContract is compiled into the owning provider. Opaque preservation does
// not interpret another provider's schema or make any archived job executable.
type TreeContract struct {
	Provider, SourceRevision, RootRelative string
	Exclude                                []string
	MaximumFiles                           int
	MaximumBytes, MaximumFileBytes         int64
}
type TreeRequest struct {
	SnapshotRoot string
	Manifest     FileEvidence
	Destination  string
}
type treeFile struct {
	Path, SHA256 string
	Bytes        int64
	SourceMode   uint32
}
type treeLink struct{ Path, Target string }
type treePlan struct {
	Version                                                int
	Provider, SourceRevision, RootRelative, ManifestSHA256 string
	Files                                                  []treeFile
	Links                                                  []treeLink
}
type TreeArchiveReceipt struct {
	Version                                              int    `json:"version"`
	State                                                string `json:"state"`
	Provider, SourceRevision, ManifestSHA256, PlanSHA256 string
	Files, Symlinks                                      int
	Bytes                                                int64
}

func treeLocal(path string) bool {
	return filepath.IsLocal(path) && filepath.ToSlash(filepath.Clean(path)) == path && !strings.Contains(path, "\\")
}
func treePlanSHA(p treePlan) string {
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func treeSelection(ctx context.Context, c TreeContract, q TreeRequest) (plan treePlan, resultErr error) {
	if c.Provider == "" || len(c.Provider) > 80 || len(c.SourceRevision) != 40 || !treeLocal(c.RootRelative) || c.MaximumFiles < 1 || c.MaximumFiles > 1_000_000 || c.MaximumBytes < 1 || c.MaximumFileBytes < 1 || !filepath.IsAbs(q.SnapshotRoot) || filepath.Clean(q.SnapshotRoot) != q.SnapshotRoot || q.Manifest.Bytes < 1 || q.Manifest.Bytes > 64<<20 || !digest(q.Manifest.SHA256) {
		return plan, ErrUnverified
	}
	if revision, err := hex.DecodeString(c.SourceRevision); err != nil || len(revision) != 20 || hex.EncodeToString(revision) != c.SourceRevision {
		return plan, ErrUnverified
	}
	for _, p := range c.Exclude {
		if !treeLocal(p) {
			return plan, ErrUnverified
		}
	}
	if noLinks(q.SnapshotRoot) != nil || overlap(q.SnapshotRoot, q.Destination) || overlap(q.Destination, q.SnapshotRoot) {
		return plan, ErrUnverified
	}
	if _, err := privatefile.CheckRoot(q.SnapshotRoot); err != nil {
		return plan, ErrUnverified
	}
	source, err := openSource(q.Manifest, false)
	if err != nil {
		return plan, err
	}
	defer source.f.Close()
	var raw bytes.Buffer
	if err = source.copy(ctx, &raw, q.Manifest); err != nil {
		return plan, err
	}
	var m struct {
		Files map[string]struct {
			Bytes  int64  `json:"bytes"`
			SHA256 string `json:"sha256"`
			Mode   uint32 `json:"mode"`
		} `json:"files"`
		Symlinks map[string]string `json:"symlinks"`
	}
	if decodeStrict(raw.Bytes(), &m) != nil {
		return plan, ErrUnverified
	}
	plan = treePlan{Version: 1, Provider: c.Provider, SourceRevision: c.SourceRevision, RootRelative: c.RootRelative, ManifestSHA256: q.Manifest.SHA256, Files: []treeFile{}, Links: []treeLink{}}
	prefix := c.RootRelative + "/"
	excluded := map[string]bool{}
	for _, p := range c.Exclude {
		excluded[p] = true
	}
	var total int64
	for path, v := range m.Files {
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		relative := strings.TrimPrefix(path, prefix)
		if !treeLocal(relative) || !treeLocal(path) || v.Bytes < 0 || v.Bytes > c.MaximumFileBytes || !digest(v.SHA256) || v.Mode&^0777 != 0 {
			return plan, ErrUnverified
		}
		for part := path; part != "."; part = filepath.ToSlash(filepath.Dir(part)) {
			if _, ok := m.Symlinks[part]; ok {
				return plan, ErrUnverified
			}
		}
		if excluded[relative] {
			continue
		}
		if total > c.MaximumBytes-v.Bytes {
			return plan, ErrUnverified
		}
		total += v.Bytes
		plan.Files = append(plan.Files, treeFile{relative, v.SHA256, v.Bytes, v.Mode})
		if len(plan.Files) > c.MaximumFiles {
			return plan, ErrUnverified
		}
	}
	for path, target := range m.Symlinks {
		if strings.HasPrefix(path, prefix) {
			relative := strings.TrimPrefix(path, prefix)
			if !treeLocal(relative) {
				return plan, ErrUnverified
			}
			plan.Links = append(plan.Links, treeLink{relative, target})
			if len(plan.Links) > c.MaximumFiles {
				return plan, ErrUnverified
			}
		}
	}
	sort.Slice(plan.Files, func(i, j int) bool { return plan.Files[i].Path < plan.Files[j].Path })
	sort.Slice(plan.Links, func(i, j int) bool { return plan.Links[i].Path < plan.Links[j].Path })
	return plan, source.check()
}

// VerifyTree validates a previously preserved artifact without consulting the
// old source paths. The caller must pin the expected plan digest in its own
// provider/coordinator receipt; this read-only check grants no activation.
func VerifyTree(ctx context.Context, destination, expectedPlanSHA string) (TreeArchiveReceipt, error) {
	if !digest(expectedPlanSHA) || !filepath.IsAbs(destination) || filepath.Clean(destination) != destination {
		return TreeArchiveReceipt{}, ErrUnverified
	}
	raw, err := privatefile.Read(filepath.Join(destination, "intent.json"), 64<<20)
	if err != nil {
		return TreeArchiveReceipt{}, ErrUnverified
	}
	var plan treePlan
	if decodeStrict(raw, &plan) != nil || plan.Version != 1 || treePlanSHA(plan) != expectedPlanSHA || !treeLocal(plan.RootRelative) || len(plan.Files) > 1_000_000 || len(plan.Links) > 1_000_000 {
		return TreeArchiveReceipt{}, ErrUnverified
	}
	seen := map[string]bool{}
	for _, entry := range plan.Files {
		if !treeLocal(entry.Path) || !digest(entry.SHA256) || entry.Bytes < 0 || entry.Bytes > 1<<40 || seen[entry.Path] {
			return TreeArchiveReceipt{}, ErrUnverified
		}
		seen[entry.Path] = true
	}
	for _, link := range plan.Links {
		if !treeLocal(link.Path) || seen[link.Path] {
			return TreeArchiveReceipt{}, ErrUnverified
		}
		seen[link.Path] = true
	}
	return verifyTreeArchive(ctx, destination, plan)
}
func treeSummary(p treePlan) TreeArchiveReceipt {
	out := TreeArchiveReceipt{Version: 1, State: "preserved_only", Provider: p.Provider, SourceRevision: p.SourceRevision, ManifestSHA256: p.ManifestSHA256, PlanSHA256: treePlanSHA(p), Files: len(p.Files), Symlinks: len(p.Links)}
	for _, f := range p.Files {
		out.Bytes += f.Bytes
	}
	return out
}
func openTreeSource(path string, entry treeFile) (*sourceHeld, error) {
	if !filepath.IsAbs(path) || !digest(entry.SHA256) || entry.Bytes < 0 || noLinks(path) != nil {
		return nil, ErrUnverified
	}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, ErrUnverified
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != entry.Bytes {
		f.Close()
		return nil, ErrUnverified
	}
	h := &sourceHeld{f, st, path, false}
	if h.check() != nil {
		f.Close()
		return nil, ErrUnverified
	}
	return h, nil
}
func syncTreeDir(root *os.Root, path string) error {
	f, e := root.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

// PreserveTree stores every selected approved file and inert symlink fact in a
// new owner-only archive. It verifies actual bytes/FD versions at both edges,
// preserves partial failures, and never initializes business stores or jobs.
// Existing destinations may only verify an already complete identical archive.
func PreserveTree(ctx context.Context, c TreeContract, q TreeRequest) (result TreeArchiveReceipt, resultErr error) {
	plan, err := treeSelection(ctx, c, q)
	if err != nil {
		return result, err
	}
	if raw, err := json.Marshal(plan); err != nil || len(raw) > 64<<20 {
		return result, ErrUnverified
	}
	if !filepath.IsAbs(q.Destination) || filepath.Clean(q.Destination) != q.Destination {
		return result, ErrUnverified
	}
	if _, err = privatefile.CheckRoot(filepath.Dir(q.Destination)); err != nil {
		return result, err
	}
	if _, err = os.Lstat(q.Destination); err == nil {
		return verifyTreeArchive(ctx, q.Destination, plan)
	} else if !os.IsNotExist(err) {
		return result, err
	}
	sourceRoot := filepath.Join(q.SnapshotRoot, filepath.FromSlash(c.RootRelative))
	if noLinks(sourceRoot) != nil {
		return result, ErrUnverified
	}
	sourceInfo, err := os.Stat(sourceRoot)
	if err != nil || !sourceInfo.IsDir() || sourceInfo.Mode().Perm()&0222 != 0 {
		return result, ErrUnverified
	}
	if err = os.Mkdir(q.Destination, 0700); err != nil {
		return result, err
	}
	root, err := os.OpenRoot(q.Destination)
	if err != nil {
		return result, err
	}
	defer root.Close()
	rootInfo, err := root.Stat(".")
	if err != nil {
		return result, err
	}
	check := func() error {
		now, e := os.Stat(sourceRoot)
		target, t := os.Lstat(q.Destination)
		if e != nil || t != nil || !os.SameFile(sourceInfo, now) || !os.SameFile(rootInfo, target) || noLinks(q.Destination) != nil || noLinks(sourceRoot) != nil || !reflect.DeepEqual(sourceInfo.ModTime(), now.ModTime()) || sourceInfo.Mode() != now.Mode() {
			return ErrUnverified
		}
		return ctx.Err()
	}
	if err = privatefile.JSON(filepath.Join(q.Destination, "intent.json"), plan); err != nil {
		return result, err
	}
	if err = root.Mkdir("files", 0700); err != nil {
		return result, err
	}
	for _, entry := range plan.Files {
		if err = check(); err != nil {
			return result, err
		}
		source, err := openTreeSource(filepath.Join(sourceRoot, filepath.FromSlash(entry.Path)), entry)
		if err != nil {
			return result, err
		}
		if source.info.Mode().Perm()&0222 != 0 {
			source.f.Close()
			return result, ErrUnverified
		}
		parent := filepath.ToSlash(filepath.Dir(entry.Path))
		if parent != "." {
			if err = root.MkdirAll("files/"+parent, 0700); err != nil {
				source.f.Close()
				return result, err
			}
		}
		target, err := root.OpenFile("files/"+entry.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			source.f.Close()
			return result, err
		}
		err = source.copy(ctx, target, FileEvidence{source.path, entry.Bytes, entry.SHA256})
		err = errors.Join(err, target.Sync(), target.Close(), source.f.Close())
		if err != nil {
			return result, err
		}
		if err = root.Chmod("files/"+entry.Path, 0400); err != nil {
			return result, err
		}
		if err = syncTreeDir(root, "files/"+parent); err != nil {
			return result, err
		}
	}
	if err = check(); err != nil {
		return result, err
	}
	result = treeSummary(plan)
	if err = privatefile.JSON(filepath.Join(q.Destination, "receipt.json"), result); err != nil {
		return TreeArchiveReceipt{}, err
	}
	if err = syncTreeDir(root, "."); err != nil {
		return TreeArchiveReceipt{}, err
	}
	// Verify the durable archive independently; no source database is opened.
	return verifyTreeArchive(ctx, q.Destination, plan)
}
func verifyTreeArchive(ctx context.Context, path string, plan treePlan) (TreeArchiveReceipt, error) {
	expected := treeSummary(plan)
	if _, err := privatefile.CheckRoot(path); err != nil {
		return TreeArchiveReceipt{}, ErrUnverified
	}
	raw, err := privatefile.Read(filepath.Join(path, "intent.json"), 64<<20)
	if err != nil {
		return TreeArchiveReceipt{}, ErrUnverified
	}
	var actual treePlan
	if decodeStrict(raw, &actual) != nil || !reflect.DeepEqual(actual, plan) {
		return TreeArchiveReceipt{}, ErrUnverified
	}
	raw, err = privatefile.Read(filepath.Join(path, "receipt.json"), 16<<10)
	if err != nil {
		return TreeArchiveReceipt{}, ErrUnverified
	}
	var receipt TreeArchiveReceipt
	if decodeStrict(raw, &receipt) != nil || receipt != expected {
		return TreeArchiveReceipt{}, ErrUnverified
	}
	known := map[string]bool{"intent.json": true, "receipt.json": true}
	for _, entry := range plan.Files {
		file := filepath.Join(path, "files", filepath.FromSlash(entry.Path))
		held, err := openTreeSource(file, entry)
		if err != nil {
			return TreeArchiveReceipt{}, ErrUnverified
		}
		if held.info.Mode().Perm() != 0400 {
			held.f.Close()
			return TreeArchiveReceipt{}, ErrUnverified
		}
		err = held.copy(ctx, io.Discard, FileEvidence{file, entry.Bytes, entry.SHA256})
		held.f.Close()
		if err != nil {
			return TreeArchiveReceipt{}, err
		}
		known["files/"+entry.Path] = true
	}
	err = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return ErrUnverified
		}
		relative, _ := filepath.Rel(path, p)
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !known[filepath.ToSlash(relative)] {
			return ErrUnverified
		}
		return nil
	})
	if err != nil {
		return TreeArchiveReceipt{}, err
	}
	return receipt, nil
}
