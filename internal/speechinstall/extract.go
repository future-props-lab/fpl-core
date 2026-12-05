package speechinstall

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"golang.org/x/text/unicode/norm"
)

// Fixed runtime/source archives, not user uploads: these bounds apply only to
// unpacked Python/uv/official source. Weight files are not archives.
const maxTarEntries = 50000
const maxTarNames = 8 << 20
const maxExpandedBytes int64 = 2 << 30
const maxTarWireBytes int64 = maxExpandedBytes + 64<<20

type tarEntry struct {
	Name       string `json:"name"`
	Kind       byte   `json:"kind"`
	Size       int64  `json:"size"`
	Executable bool   `json:"executable"`
	Link       string `json:"link,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
}
type ExtractionSummary struct {
	Entries         int    `json:"entries"`
	Bytes           int64  `json:"bytes"`
	InventorySHA256 string `json:"inventory_sha256"`
	ArtifactSHA256  string `json:"artifact_sha256"`
}
type extractionRecord struct {
	Version        int               `json:"version"`
	OperationID    string            `json:"operation_id"`
	ArtifactSHA256 string            `json:"artifact_sha256"`
	ContractSHA256 string            `json:"contract_sha256"`
	Phase          string            `json:"phase"`
	Inventory      []tarEntry        `json:"inventory"`
	Summary        ExtractionSummary `json:"summary"`
}
type tarStream struct {
	gzip    *gzip.Reader
	limited *io.LimitedReader
	tar     *tar.Reader
}

func openTar(a *VerifiedArtifact) (*tarStream, error) {
	g, e := gzip.NewReader(io.NewSectionReader(a.file, 0, a.record.Artifact.Size))
	if e != nil {
		return nil, problem("install_archive_invalid")
	}
	limited := &io.LimitedReader{R: g, N: maxTarWireBytes + 1}
	return &tarStream{g, limited, tar.NewReader(limited)}, nil
}
func (t *tarStream) finish(ctx context.Context, scope Scope) error {
	buf := make([]byte, 64<<10)
	for {
		if e := check(ctx, scope); e != nil {
			return e
		}
		n, e := t.limited.Read(buf)
		if t.limited.N <= 0 {
			return problem("install_archive_capacity")
		}
		for _, b := range buf[:n] {
			if b != 0 {
				return problem("install_archive_trailing_data")
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return problem("install_archive_invalid")
		}
		if n == 0 {
			return problem("install_archive_invalid")
		}
	}
	if e := t.gzip.Close(); e != nil {
		return problem("install_archive_invalid")
	}
	return nil
}
func tarName(name string) (string, error) {
	if !utf8.ValidString(name) || strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) {
		return "", problem("install_archive_path")
	}
	for strings.HasPrefix(name, "./") {
		name = strings.TrimPrefix(name, "./")
	}
	name = strings.TrimSuffix(name, "/")
	if name == "" || name == "." {
		return "", nil
	}
	if path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || len(name) > 4096 {
		return "", problem("install_archive_path")
	}
	return name, nil
}
func entry(h *tar.Header) (tarEntry, error) {
	name, e := tarName(h.Name)
	if e != nil {
		return tarEntry{}, e
	}
	kind := h.Typeflag
	if kind == tar.TypeRegA {
		kind = tar.TypeReg
	}
	if name == "" && kind != tar.TypeDir {
		return tarEntry{}, problem("install_archive_path")
	}
	if kind != tar.TypeReg && kind != tar.TypeDir && kind != tar.TypeSymlink && kind != tar.TypeLink {
		return tarEntry{}, problem("install_archive_type")
	}
	if h.Size < 0 || h.Size > maxExpandedBytes || kind != tar.TypeReg && h.Size != 0 {
		return tarEntry{}, problem("install_archive_capacity")
	}
	if len(h.Linkname) > 4096 || !utf8.ValidString(h.Linkname) || strings.ContainsAny(h.Linkname, "\\\x00") {
		return tarEntry{}, problem("install_archive_link")
	}
	if kind == tar.TypeLink || kind == tar.TypeSymlink {
		if h.Linkname == "" || path.IsAbs(h.Linkname) {
			return tarEntry{}, problem("install_archive_link")
		}
	}
	return tarEntry{name, kind, h.Size, h.Mode&0111 != 0, h.Linkname, ""}, nil
}
func scanTar(ctx context.Context, a *VerifiedArtifact, scope Scope) ([]tarEntry, ExtractionSummary, error) {
	stream, e := openTar(a)
	if e != nil {
		return nil, ExtractionSummary{}, e
	}
	defer stream.gzip.Close()
	entries := []tarEntry{}
	names := map[string]bool{}
	nameBytes := 0
	var total int64
	headers := 0
	for {
		if e = check(ctx, scope); e != nil {
			return nil, ExtractionSummary{}, e
		}
		h, err := stream.tar.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, ExtractionSummary{}, problem("install_archive_invalid")
		}
		headers++
		if headers > maxTarEntries {
			return nil, ExtractionSummary{}, problem("install_archive_capacity")
		}
		v, err := entry(h)
		if err != nil {
			return nil, ExtractionSummary{}, err
		}
		if v.Name == "" {
			continue
		}
		if names[archiveFold(v.Name)] {
			return nil, ExtractionSummary{}, problem("install_archive_duplicate")
		}
		names[archiveFold(v.Name)] = true
		nameBytes += len(v.Name) + len(v.Link)
		if len(entries) >= maxTarEntries || nameBytes > maxTarNames || v.Size > maxExpandedBytes-total {
			return nil, ExtractionSummary{}, problem("install_archive_capacity")
		}
		total += v.Size
		if v.Kind == tar.TypeReg {
			v.SHA256, err = copyHash(ctx, stream.tar, io.Discard, v.Size, scope)
			if err != nil {
				return nil, ExtractionSummary{}, err
			}
		}
		entries = append(entries, v)
	}
	if e = stream.finish(ctx, scope); e != nil {
		return nil, ExtractionSummary{}, e
	}
	if len(entries) == 0 {
		return nil, ExtractionSummary{}, problem("install_archive_empty")
	}
	if e = validateLinks(entries); e != nil {
		return nil, ExtractionSummary{}, e
	}
	raw, _ := json.Marshal(entries)
	return entries, ExtractionSummary{len(entries), total, sha(raw), a.record.Artifact.SHA256}, nil
}
func validateLinks(entries []tarEntry) error {
	lookup := map[string]tarEntry{}
	folded := map[string]string{}
	for _, v := range entries {
		lookup[v.Name] = v
		folded[archiveFold(v.Name)] = v.Name
	}
	// An archive may not write beneath either a link or a regular file, even if
	// a later link target would remain inside the extraction root.
	for _, v := range entries {
		for p := path.Dir(v.Name); p != "."; p = path.Dir(p) {
			if original, ok := folded[archiveFold(p)]; ok && original != p {
				return problem("install_archive_alias")
			}
			if parent, ok := lookup[p]; ok && parent.Kind != tar.TypeDir {
				return problem("install_archive_link_parent")
			}
			if _, ok := lookup[p]; !ok {
				lookup[p] = tarEntry{Name: p, Kind: tar.TypeDir}
				folded[archiveFold(p)] = p
				if len(lookup) > 100000 {
					return problem("install_archive_capacity")
				}
			}
		}
	}
	for _, v := range entries {
		if v.Kind != tar.TypeLink && v.Kind != tar.TypeSymlink {
			continue
		}
		target := v.Link
		if v.Kind == tar.TypeSymlink {
			target = path.Dir(v.Name) + "/" + target
		}
		resolved, e := resolveArchivePath(target, lookup, folded, map[string]bool{v.Name: true})
		if e != nil {
			return e
		}
		if v.Kind == tar.TypeLink {
			leaf, ok := lookup[resolved]
			if !ok || leaf.Kind != tar.TypeReg {
				return problem("install_archive_hardlink")
			}
		}
	}
	return nil
}

// Resolve lexical '..' only after resolving link prefixes. Cleaning first
// would incorrectly accept a link that walks out through another link.
func resolveArchivePath(target string, lookup map[string]tarEntry, folded map[string]string, seen map[string]bool) (string, error) {
	if path.IsAbs(target) || len(seen) > 64 {
		return "", problem("install_archive_link")
	}
	parts := strings.Split(target, "/")
	resolved := []string{}
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			if len(resolved) == 0 {
				return "", problem("install_archive_link_escape")
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		resolved = append(resolved, p)
		candidate := strings.Join(resolved, "/")
		if original, ok := folded[archiveFold(candidate)]; ok && original != candidate {
			return "", problem("install_archive_alias")
		}
		if v, ok := lookup[candidate]; ok && (v.Kind == tar.TypeSymlink || v.Kind == tar.TypeLink) {
			if seen[candidate] {
				return "", problem("install_archive_link_cycle")
			}
			next := map[string]bool{}
			for k, value := range seen {
				next[k] = value
			}
			next[candidate] = true
			link := v.Link
			if v.Kind == tar.TypeSymlink {
				link = path.Dir(candidate) + "/" + link
			}
			to, e := resolveArchivePath(link, lookup, folded, next)
			if e != nil {
				return "", e
			}
			resolved = nil
			if to != "." {
				resolved = strings.Split(to, "/")
			}
		}
	}
	if len(resolved) == 0 {
		return ".", nil
	}
	return strings.Join(resolved, "/"), nil
}

// ExtractTar produces only verified extracted-file facts. It never runs a
// command, writes ready, promotes an environment or clears the pending gate.
func (o *Operation) ExtractTar(ctx context.Context, a *VerifiedArtifact, scope Scope) (ExtractionSummary, error) {
	if o == nil || a == nil || a.operation != o || a.record.Role != "python" && a.record.Role != "uv" && a.record.Role != "source" {
		return ExtractionSummary{}, problem("install_archive_binding")
	}
	if e := o.enter(ctx); e != nil {
		return ExtractionSummary{}, e
	}
	defer func() { <-o.serial }()
	if e := check(ctx, scope); e != nil {
		return ExtractionSummary{}, e
	}
	if e := a.check(); e != nil {
		return ExtractionSummary{}, e
	}
	verified, e := copyHash(ctx, io.NewSectionReader(a.file, 0, a.record.Artifact.Size), io.Discard, a.record.Artifact.Size, scope)
	if e != nil || verified != a.record.Artifact.SHA256 {
		return ExtractionSummary{}, problem("install_artifact_integrity")
	}
	inventory, summary, e := scanTar(ctx, a, scope)
	if e != nil {
		return ExtractionSummary{}, e
	}
	if e = a.check(); e != nil {
		return ExtractionSummary{}, e
	}
	if e = check(ctx, scope); e != nil {
		return ExtractionSummary{}, e
	}
	slot := "extracted-" + a.record.Role
	if e = o.root.Mkdir(slot, 0700); e != nil {
		return ExtractionSummary{}, problem("install_extraction_exists")
	}
	if e = syncRoot(o.root); e != nil {
		return ExtractionSummary{}, problem("install_extraction_unconfirmed")
	}
	root, e := o.root.OpenRoot(slot)
	if e != nil {
		return ExtractionSummary{}, problem("install_extraction_unconfirmed")
	}
	defer root.Close()
	info, e := root.Stat(".")
	if e != nil {
		return ExtractionSummary{}, problem("install_extraction_unconfirmed")
	}
	rootCheck := func() error {
		if e := a.check(); e != nil {
			return e
		}
		named, e := o.root.Lstat(slot)
		held, he := root.Stat(".")
		if e != nil || he != nil || !os.SameFile(info, named) || !os.SameFile(info, held) {
			return problem("install_extraction_changed")
		}
		return nil
	}
	dirs := map[string]bool{".": true}
	for _, v := range inventory {
		if v.Kind == tar.TypeDir {
			dirs[v.Name] = true
		}
		for p := path.Dir(v.Name); p != "."; p = path.Dir(p) {
			dirs[p] = true
		}
	}
	ordered := []string{}
	for p := range dirs {
		if p != "." {
			ordered = append(ordered, p)
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if strings.Count(ordered[i], "/") != strings.Count(ordered[j], "/") {
			return strings.Count(ordered[i], "/") < strings.Count(ordered[j], "/")
		}
		return ordered[i] < ordered[j]
	})
	for _, p := range ordered {
		if e = check(ctx, scope); e != nil {
			return summary, e
		}
		if e = rootCheck(); e != nil {
			return summary, e
		}
		if e = root.Mkdir(p, 0700); e != nil {
			return summary, problem("install_extraction_unconfirmed")
		}
	}
	stream, e := openTar(a)
	if e != nil {
		return summary, e
	}
	defer stream.gzip.Close()
	index := 0
	for {
		h, err := stream.tar.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return summary, problem("install_archive_changed")
		}
		v, err := entry(h)
		if err != nil {
			return summary, err
		}
		if v.Name == "" {
			continue
		}
		if index >= len(inventory) {
			return summary, problem("install_archive_changed")
		}
		expected := inventory[index]
		index++
		expectedSHA := expected.SHA256
		expected.SHA256 = ""
		if v != expected {
			return summary, problem("install_archive_changed")
		}
		if v.Kind != tar.TypeReg {
			continue
		}
		if e = check(ctx, scope); e != nil {
			return summary, e
		}
		if e = rootCheck(); e != nil {
			return summary, e
		}
		mode := os.FileMode(0600)
		if v.Executable {
			mode = 0700
		}
		f, e := root.OpenFile(v.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if e != nil {
			return summary, problem("install_extraction_unconfirmed")
		}
		actual, ce := copyHash(ctx, stream.tar, f, v.Size, scope)
		se := f.Sync()
		closeErr := f.Close()
		if ce != nil || se != nil || closeErr != nil || actual != expectedSHA {
			return summary, problem("install_extraction_unconfirmed")
		}
	}
	if index != len(inventory) {
		return summary, problem("install_archive_changed")
	}
	if e = stream.finish(ctx, scope); e != nil {
		return summary, e
	}
	if e = rootCheck(); e != nil {
		return summary, e
	}
	lookup := map[string]tarEntry{}
	folded := map[string]string{}
	for _, v := range inventory {
		lookup[v.Name] = v
		folded[archiveFold(v.Name)] = v.Name
	}
	for _, v := range inventory {
		if v.Kind != tar.TypeLink && v.Kind != tar.TypeSymlink {
			continue
		}
		if e = check(ctx, scope); e != nil {
			return summary, e
		}
		if e = rootCheck(); e != nil {
			return summary, e
		}
		if v.Kind == tar.TypeSymlink {
			e = root.Symlink(v.Link, v.Name)
		} else {
			target, err := resolveArchivePath(v.Link, lookup, folded, map[string]bool{v.Name: true})
			if err != nil {
				return summary, err
			}
			e = root.Link(target, v.Name)
		}
		if e != nil {
			return summary, problem("install_extraction_unconfirmed")
		}
	}
	// Verify named contents after all links exist; no untrusted path becomes a
	// command input from only a successful tar exit or a ready marker.
	if e = verifyExtracted(ctx, root, inventory, scope); e != nil {
		return summary, e
	}
	for i := len(ordered) - 1; i >= 0; i-- {
		f, e := root.Open(ordered[i])
		if e != nil {
			return summary, problem("install_extraction_unconfirmed")
		}
		e = f.Sync()
		f.Close()
		if e != nil {
			return summary, problem("install_extraction_unconfirmed")
		}
	}
	if e = syncRoot(root); e != nil {
		return summary, problem("install_extraction_unconfirmed")
	}
	if e = rootCheck(); e != nil {
		return summary, e
	}
	record := extractionRecord{1, o.record.OperationID, a.record.Artifact.SHA256, o.record.ContractSHA256, "extracted", inventory, summary}
	raw, _ := json.Marshal(record)
	if len(raw) > 32<<20 {
		return summary, problem("install_inventory_capacity")
	}
	if e = exclusive(o.root, slot+".json", raw); e != nil {
		return summary, problem("install_extraction_receipt_unconfirmed")
	}
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "artifact_extracted", ArtifactSHA256: a.record.Artifact.SHA256, Bytes: summary.Bytes}); e != nil {
		return summary, problem("install_observation_unconfirmed")
	}
	if e = check(ctx, scope); e != nil {
		return summary, e
	}
	return summary, nil
}
func verifyExtracted(ctx context.Context, root *os.Root, inventory []tarEntry, scope Scope) error {
	lookup := map[string]tarEntry{}
	folded := map[string]string{}
	for _, v := range inventory {
		lookup[v.Name] = v
		folded[archiveFold(v.Name)] = v.Name
	}
	all := map[string]bool{".": true}
	for _, v := range inventory {
		all[v.Name] = true
		for p := path.Dir(v.Name); p != "."; p = path.Dir(p) {
			all[p] = true
		}
	}
	if e := verifyNames(ctx, root, all, scope); e != nil {
		return e
	}

	for _, v := range inventory {
		if e := check(ctx, scope); e != nil {
			return e
		}
		i, e := root.Lstat(v.Name)
		if e != nil {
			return problem("install_extraction_changed")
		}
		switch v.Kind {
		case tar.TypeDir:
			if !i.IsDir() || i.Mode().Perm() != 0700 {
				return problem("install_extraction_changed")
			}
		case tar.TypeSymlink:
			target, e := root.Readlink(v.Name)
			if e != nil || target != v.Link || i.Mode()&os.ModeSymlink == 0 {
				return problem("install_extraction_changed")
			}
		case tar.TypeLink:
			target, e := resolveArchivePath(v.Link, lookup, folded, map[string]bool{v.Name: true})
			if e != nil {
				return e
			}
			other, e := root.Lstat(target)
			if e != nil || !i.Mode().IsRegular() || !os.SameFile(i, other) {
				return problem("install_extraction_changed")
			}
		case tar.TypeReg:
			mode := os.FileMode(0600)
			if v.Executable {
				mode = 0700
			}
			if !i.Mode().IsRegular() || i.Mode().Perm() != mode || i.Size() != v.Size {
				return problem("install_extraction_changed")
			}
			f, e := root.Open(v.Name)
			if e != nil {
				return problem("install_extraction_changed")
			}
			held, he := f.Stat()
			actual, ce := copyHash(ctx, f, io.Discard, v.Size, scope)
			after, ae := f.Stat()
			f.Close()
			if he != nil || ce != nil || ae != nil || !sameVersion(i, held) || !sameVersion(held, after) || actual != v.SHA256 {
				return problem("install_extraction_changed")
			}
		}
	}
	return nil
}

func verifyNames(ctx context.Context, root *os.Root, all map[string]bool, scope Scope) error {
	queue := []string{"."}
	seen := 1
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		if e := check(ctx, scope); e != nil {
			return e
		}
		f, e := root.Open(dir)
		if e != nil {
			return problem("install_extraction_changed")
		}
		held, he := f.Stat()
		named, ne := root.Lstat(dir)
		if he != nil || ne != nil || !held.IsDir() || !named.IsDir() || held.Mode().Perm() != 0700 || !os.SameFile(held, named) {
			f.Close()
			return problem("install_extraction_changed")
		}
		for {
			if e = check(ctx, scope); e != nil {
				f.Close()
				return e
			}
			entries, err := f.ReadDir(128)
			for _, entry := range entries {
				name := path.Join(dir, entry.Name())
				seen++
				if !all[name] || seen > len(all) {
					f.Close()
					return problem("install_extraction_unknown_files")
				}
				if entry.IsDir() {
					queue = append(queue, name)
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				f.Close()
				return problem("install_extraction_changed")
			}
		}
		if e = f.Close(); e != nil {
			return problem("install_extraction_changed")
		}
	}
	if seen != len(all) {
		return problem("install_extraction_changed")
	}
	return nil
}

func archiveFold(name string) string { return textutil.Fold(norm.NFC.String(name)) }
