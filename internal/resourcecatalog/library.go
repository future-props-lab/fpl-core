// Package resourcecatalog reads declared public resources from immutable Git
// objects. It never executes repository content or treats a clone as an install.
package resourcecatalog

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"go.yaml.in/yaml/v4"
)

type Source struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	Ref  string `json:"ref"`
}
type Preview struct {
	Path  string `json:"path" yaml:"path"`
	Kind  string `json:"kind" yaml:"kind"`
	Label string `json:"label,omitempty" yaml:"label"`
}
type Dependency struct {
	ID      string `json:"id" yaml:"id"`
	Version string `json:"version" yaml:"version"`
}
type Item struct {
	Key          string       `json:"key"`
	ID           string       `json:"id" yaml:"id"`
	Name         string       `json:"name" yaml:"name"`
	Description  string       `json:"description" yaml:"description"`
	Type         string       `json:"type" yaml:"type"`
	Version      string       `json:"version" yaml:"version"`
	Origin       string       `json:"origin" yaml:"origin"`
	License      string       `json:"license" yaml:"license"`
	Status       string       `json:"status" yaml:"status"`
	Format       string       `json:"format" yaml:"format"`
	Entry        string       `json:"entry" yaml:"entry"`
	Files        []string     `json:"files" yaml:"files"`
	Tags         []string     `json:"tags" yaml:"tags"`
	Targets      []string     `json:"targets" yaml:"targets"`
	Previews     []Preview    `json:"previews" yaml:"previews"`
	Dependencies []Dependency `json:"dependencies" yaml:"dependencies"`
	Digest       string       `json:"digest"`
	Installable  bool         `json:"installable"`
	Base         string       `json:"-" yaml:"-"`
}
type Catalog struct {
	Source       Source              `json:"source"`
	Revision     string              `json:"revision"`
	Items        []Item              `json:"items"`
	Errors       []map[string]string `json:"errors"`
	RefreshError any                 `json:"refresh_error"`
	RefreshedAt  int64               `json:"refreshed_at"`
}
type file struct {
	SHA, Mode string
	Size      int64
}
type snapshot struct {
	Catalog Catalog
	Files   map[string]file
	Repo    string
	Local   bool
}
type Library struct {
	Root   string
	Client *http.Client
	mu     sync.Mutex
	cache  map[string]*snapshot
}

var SHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func invalid() error { return fault.New(422, "resource_source_invalid", "资源来源或声明无效") }
func unavailable() error {
	return fault.New(503, "resource_source_unavailable", "资源来源暂时不可用，已保留现有目录")
}
func New(root string) *Library {
	return &Library{Root: root, cache: map[string]*snapshot{}, Client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func Official() Source {
	return Source{ID: "official", Name: "FPL 官方资源", URL: "https://github.com/EmiyaredA/fpl-resources", Ref: ""}
}
func repository(s Source) (string, error) {
	u, e := url.Parse(s.URL)
	if e != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", invalid()
	}
	p := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	parts := strings.Split(p, "/")
	if len(parts) != 2 {
		return "", invalid()
	}
	for _, p := range parts {
		if !regexp.MustCompile(`^[A-Za-z0-9_.-]+$`).MatchString(p) || p == "." || p == ".." {
			return "", invalid()
		}
	}
	if strings.HasPrefix(s.Ref, "-") || strings.ContainsAny(s.Ref, "\x00\r\n") || len(s.Ref) > 240 {
		return "", invalid()
	}
	return p, nil
}
func safePath(p string) bool {
	return fs.ValidPath(p) && p != "." && !strings.Contains(p, "\\") && !strings.HasPrefix(p, ".git/")
}

type boundedGitOutput struct{ bytes.Buffer }

func (b *boundedGitOutput) Write(p []byte) (int, error) {
	if len(p) > (64<<20)-b.Len() {
		return 0, unavailable()
	}
	return b.Buffer.Write(p)
}
func git(ctx context.Context, root string, args ...string) ([]byte, error) {
	if !filepath.IsAbs(root) {
		return nil, invalid()
	}
	a := append([]string{"--no-replace-objects", "-C", root}, args...)
	var out boundedGitOutput
	cmd := exec.CommandContext(ctx, "/usr/bin/git", a...)
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if e := cmd.Run(); e != nil {
		return nil, unavailable()
	}
	return out.Bytes(), nil
}
func (l *Library) api(ctx context.Context, p string, out any) error {
	req, e := http.NewRequestWithContext(ctx, "GET", "https://api.github.com"+p, nil)
	if e != nil {
		return invalid()
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "FPL-Core-resource-library")
	r, e := l.Client.Do(req)
	if e != nil {
		return unavailable()
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return unavailable()
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 64<<20))
	if d.Decode(out) != nil {
		return unavailable()
	}
	return nil
}
func (l *Library) load(ctx context.Context, s Source, revision string) (*snapshot, error) {
	repo, e := repository(s)
	if e != nil {
		return nil, e
	}
	ref := revision
	if ref == "" {
		ref = s.Ref
		if ref == "" {
			ref = "HEAD"
		}
	}
	out := &snapshot{Catalog: Catalog{Source: s, Items: []Item{}, Errors: []map[string]string{}, RefreshedAt: time.Now().Unix()}, Files: map[string]file{}, Repo: repo}
	if l.Root != "" {
		origin, e := git(ctx, l.Root, "remote", "get-url", "origin")
		if e != nil {
			return nil, e
		}
		if strings.TrimSuffix(strings.TrimSpace(string(origin)), ".git") == strings.TrimSuffix(s.URL, ".git") {
			out.Local = true
			commit, e := git(ctx, l.Root, "rev-parse", "--verify", ref+"^{commit}")
			if e != nil {
				return nil, e
			}
			out.Catalog.Revision = strings.TrimSpace(string(commit))
			if !SHA.MatchString(out.Catalog.Revision) {
				return nil, invalid()
			}
			tree, e := git(ctx, l.Root, "ls-tree", "-rz", "-l", out.Catalog.Revision)
			if e != nil {
				return nil, e
			}
			for _, entry := range strings.Split(string(tree), "\x00") {
				if entry == "" {
					continue
				}
				meta, p, ok := strings.Cut(entry, "\t")
				fields := strings.Fields(meta)
				if !ok || len(fields) != 4 || !safePath(p) || fields[1] != "blob" {
					continue
				}
				size, _ := strconv.ParseInt(fields[3], 10, 64)
				out.Files[p] = file{SHA: fields[2], Mode: fields[0], Size: size}
			}
		}
	}
	if !out.Local {
		var commit struct {
			SHA string `json:"sha"`
		}
		if e = l.api(ctx, "/repos/"+repo+"/commits/"+url.PathEscape(ref), &commit); e != nil {
			return nil, e
		}
		if !SHA.MatchString(commit.SHA) {
			return nil, invalid()
		}
		out.Catalog.Revision = commit.SHA
		var tree struct {
			Truncated bool `json:"truncated"`
			Tree      []struct {
				Path, Mode, Type, SHA string
				Size                  int64
			} `json:"tree"`
		}
		if e = l.api(ctx, "/repos/"+repo+"/git/trees/"+commit.SHA+"?recursive=1", &tree); e != nil {
			return nil, e
		}
		if tree.Truncated || len(tree.Tree) > 50000 {
			return nil, invalid()
		}
		for _, f := range tree.Tree {
			if f.Type == "blob" && safePath(f.Path) {
				out.Files[f.Path] = file{SHA: f.SHA, Mode: f.Mode, Size: f.Size}
			}
		}
	}
	return out, nil
}
func (l *Library) content(ctx context.Context, s *snapshot, p string, limit int64) ([]byte, error) {
	f, ok := s.Files[p]
	if !ok || !safePath(p) || (f.Mode != "100644" && f.Mode != "100755") || f.Size < 0 || f.Size > limit || !SHA.MatchString(f.SHA) {
		return nil, invalid()
	}
	var raw []byte
	var e error
	if s.Local {
		raw, e = git(ctx, l.Root, "cat-file", "blob", f.SHA)
	} else {
		var blob struct{ Content, Encoding string }
		e = l.api(ctx, "/repos/"+s.Repo+"/git/blobs/"+f.SHA, &blob)
		if e == nil && blob.Encoding == "base64" {
			raw, e = base64.StdEncoding.DecodeString(strings.ReplaceAll(blob.Content, "\n", ""))
		} else {
			e = invalid()
		}
	}
	if e != nil || int64(len(raw)) != f.Size || int64(len(raw)) > limit {
		return nil, unavailable()
	}
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(raw))
	h.Write(raw)
	if hex.EncodeToString(h.Sum(nil)) != f.SHA {
		return nil, unavailable()
	}
	return raw, nil
}
func (l *Library) parse(ctx context.Context, s *snapshot, p string) (Item, error) {
	var item Item
	raw, e := l.content(ctx, s, p, 256<<10)
	if e != nil {
		return item, e
	}
	if yaml.Unmarshal(raw, &item) != nil {
		return item, invalid()
	}
	base := path.Dir(p)
	if base == "." {
		base = ""
	}
	item.Base = base
	if item.ID == "" || item.Name == "" || item.Description == "" || item.Version == "" || item.License == "" || item.Format == "" || item.Entry == "" || len(item.Files) == 0 || len(item.Files) > 1000 || len(item.Dependencies) > 30 || len(item.Previews) > 20 {
		return item, invalid()
	}
	if !strings.Contains("|skill|integration|template|workflow|preset|asset|bundle|", "|"+item.Type+"|") || (item.Status != "published" && item.Status != "draft") {
		return item, invalid()
	}
	seen := map[string]bool{}
	proof := []any{item.ID, item.Version}
	hasEntry := false
	for _, p := range item.Files {
		if !safePath(p) || seen[p] {
			return item, invalid()
		}
		seen[p] = true
		f, ok := s.Files[path.Join(base, p)]
		if !ok || (f.Mode != "100644" && f.Mode != "100755") {
			return item, invalid()
		}
		if p == item.Entry {
			hasEntry = true
		}
		proof = append(proof, []any{p, f.SHA, f.Size})
	}
	if !hasEntry {
		return item, invalid()
	}
	for _, p := range item.Previews {
		f, ok := s.Files[path.Join(base, p.Path)]
		if !safePath(p.Path) || !ok || (f.Mode != "100644" && f.Mode != "100755") {
			return item, invalid()
		}
	}
	h := sha256.Sum256([]byte(base + "\x00" + item.ID))
	item.Key = hex.EncodeToString(h[:])[:24]
	d, _ := json.Marshal(proof)
	sum := sha256.Sum256(d)
	item.Digest = hex.EncodeToString(sum[:])
	if item.Tags == nil {
		item.Tags = []string{}
	}
	if item.Targets == nil {
		item.Targets = []string{}
	}
	if item.Previews == nil {
		item.Previews = []Preview{}
	}
	if item.Dependencies == nil {
		item.Dependencies = []Dependency{}
	}
	// Browsing a declaration is not evidence that a native installer is ready.
	item.Installable = false
	return item, nil
}
func (l *Library) Catalog(ctx context.Context, s Source, revision string, refresh bool) (Catalog, error) {
	if revision != "" && !SHA.MatchString(revision) {
		return Catalog{}, invalid()
	}
	key := s.URL + "\x00" + s.Ref + "\x00" + revision
	l.mu.Lock()
	defer l.mu.Unlock()
	if old := l.cache[key]; old != nil && !refresh {
		return old.Catalog, nil
	}
	snap, e := l.load(ctx, s, revision)
	if e != nil {
		if old := l.cache[key]; old != nil {
			c := old.Catalog
			c.RefreshError = map[string]string{"message": "资源来源暂时不可用，当前仍显示已核验目录"}
			return c, nil
		}
		return Catalog{}, e
	}
	paths := []string{}
	for p := range snap.Files {
		if path.Base(p) == "resource.yaml" && !strings.HasPrefix(p, "tests/") && !strings.HasPrefix(p, "docs/") {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	if len(paths) > 300 {
		return Catalog{}, invalid()
	}
	seen := map[string]bool{}
	for _, p := range paths {
		item, e := l.parse(ctx, snap, p)
		if e != nil || seen[item.ID] {
			snap.Catalog.Errors = append(snap.Catalog.Errors, map[string]string{"path": p, "message": "资源声明或文件范围无效"})
			continue
		}
		seen[item.ID] = true
		snap.Catalog.Items = append(snap.Catalog.Items, item)
	}
	if len(snap.Catalog.Items) == 0 {
		return Catalog{}, fault.New(422, "resource_catalog_empty", "资源来源中没有有效的资源声明")
	}
	l.cache[key] = snap
	l.cache[s.URL+"\x00"+s.Ref+"\x00"+snap.Catalog.Revision] = snap
	return snap.Catalog, nil
}
func (l *Library) Detail(ctx context.Context, s Source, revision, key string) (map[string]any, error) {
	c, e := l.Catalog(ctx, s, revision, false)
	if e != nil {
		return nil, e
	}
	for _, item := range c.Items {
		if item.Key == key {
			l.mu.Lock()
			snap := l.cache[s.URL+"\x00"+s.Ref+"\x00"+c.Revision]
			l.mu.Unlock()
			raw, e := l.content(ctx, snap, path.Join(item.Base, item.Entry), 4<<20)
			if e != nil {
				return nil, e
			}
			b, _ := json.Marshal(item)
			var out map[string]any
			json.Unmarshal(b, &out)
			out["content"] = string(raw)
			out["source_url"] = s.URL + "/tree/" + c.Revision + "/" + item.Base
			out["revision"] = c.Revision
			out["dependencies_resolved"] = []Item{}
			out["preview_status"] = "declared"
			for _, dep := range item.Dependencies {
				for _, d := range c.Items {
					if dep.ID == d.ID && dep.Version == d.Version {
						out["dependencies_resolved"] = append(out["dependencies_resolved"].([]Item), d)
					}
				}
			}
			return out, nil
		}
	}
	return nil, fault.New(404, "not_found", "资源不存在")
}
func (l *Library) File(ctx context.Context, s Source, revision, key, p string) ([]byte, error) {
	c, e := l.Catalog(ctx, s, revision, false)
	if e != nil {
		return nil, e
	}
	for _, item := range c.Items {
		if item.Key != key {
			continue
		}
		allowed := false
		for _, f := range item.Files {
			if p == f {
				allowed = true
			}
		}
		for _, f := range item.Previews {
			if p == f.Path {
				allowed = true
			}
		}
		if !allowed {
			return nil, invalid()
		}
		l.mu.Lock()
		snap := l.cache[s.URL+"\x00"+s.Ref+"\x00"+c.Revision]
		l.mu.Unlock()
		return l.content(ctx, snap, path.Join(item.Base, p), 32<<20)
	}
	return nil, invalid()
}
