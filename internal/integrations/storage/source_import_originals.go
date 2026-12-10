package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const sourceSkillPlanName = "skill-originals.json"

type sourceSkillFile struct {
	Source, Target, SHA256 string
	Bytes                  int64
}
type sourceSkillPlan struct {
	Version      int
	IntentSHA256 string
	Files        []sourceSkillFile
	Proof        string
}

func sourceInteger(r sourceImportRow, k string) (int64, error) {
	for i, c := range r.Columns {
		if c == k && r.Values[i].Kind == "integer" {
			return strconv.ParseInt(r.Values[i].Value, 10, 64)
		}
	}
	return 0, ErrSourceIntegrations
}
func sourceSkillPlanBody(p sourceSkillPlan) []byte {
	p.Proof = ""
	raw, _ := jsonio.Bytes(p)
	return raw
}

func (m SourceAccountImporter) sourceSkillSelection(ctx context.Context, q SourceReadRequest, p sourceAccountIntent, sha string) (sourceSkillPlan, error) {
	out := sourceSkillPlan{Version: 1, IntentSHA256: sha, Files: []sourceSkillFile{}}
	manifest, e := sourcebusiness.ReadManifest(ctx, q.Business.Manifest)
	if e != nil {
		return out, e
	}
	seen := map[string]bool{}
	var total int64
	for _, r := range p.Body.Rows {
		if r.Table != "integration_skill_versions" {
			continue
		}
		skill, version := sourceImportText(r, "skill_id"), sourceImportText(r, "version")
		if !validSkillSegment(skill) || !skillVersionPattern.MatchString(version) {
			return out, ErrSourceIntegrations
		}
		source := path.Dir(SourceIntegrationsPath) + "/accounts/" + q.SourceOwner + "/integrations/skills/" + skill + "/" + version + "/"
		target := "accounts/local-owner/integrations/skills/" + skill + "/" + version + "/"
		count, e := sourceInteger(r, "file_count")
		if e != nil {
			return out, e
		}
		size, e := sourceInteger(r, "expanded_bytes")
		if e != nil {
			return out, e
		}
		var actualCount, actualSize int64
		for name, entry := range manifest.Files {
			if !strings.HasPrefix(name, source) {
				continue
			}
			rel := strings.TrimPrefix(name, source)
			if !fs.ValidPath(rel) || strings.ContainsAny(rel, "\\\x00") || !sourceImportSHA(entry.SHA256) || entry.Bytes < 0 || entry.Bytes > 32<<20 || entry.Mode > 0777 || seen[target+rel] {
				return out, ErrSourceIntegrations
			}
			seen[target+rel] = true
			actualCount++
			actualSize += entry.Bytes
			total += entry.Bytes
			out.Files = append(out.Files, sourceSkillFile{name, target + rel, entry.SHA256, entry.Bytes})
		}
		for name := range manifest.Symlinks {
			if strings.HasPrefix(name, source) {
				return out, ErrSourceIntegrations
			}
		}
		if actualCount != count || actualSize != size || count < 1 || count > 1000 || total > 512<<20 || len(out.Files) > 50000 {
			return out, ErrSourceIntegrations
		}
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].Target < out.Files[j].Target })
	if e = ctx.Err(); e != nil {
		return out, e
	}
	return out, nil
}

func (m SourceAccountImporter) skillPlanDirectory() (*os.Root, error) {
	root, e := openSourceMaintenanceRoot(m.Store.root)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	return sourceMaintenanceChild(root, sourceAccountIntentDirectory)
}
func (m SourceAccountImporter) readSkillPlan(dir *os.Root, expected sourceSkillPlan) (bool, error) {
	if _, e := dir.Lstat(sourceSkillPlanName); errors.Is(e, os.ErrNotExist) {
		return false, nil
	} else if e != nil {
		return false, e
	}
	f, e := sourceMaintenanceOpen(dir, sourceSkillPlanName, 16<<20)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return false, e
	}
	raw, e := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if e != nil || len(raw) > 16<<20 {
		return false, ErrSourceIntegrations
	}
	var stored sourceSkillPlan
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&stored) != nil || d.Decode(new(any)) != io.EOF {
		return false, ErrSourceIntegrations
	}
	plain, e := m.Reader.TargetCipher.Decrypt(stored.Proof)
	if e != nil || plain != "FPL-SOURCE-SKILL-ORIGINALS-v1:"+sourceImportHash(sourceSkillPlanBody(stored)) {
		return false, ErrSourceIntegrations
	}
	stored.Proof = ""
	if !reflect.DeepEqual(stored, expected) {
		return false, ErrSourceIntegrations
	}
	return true, sourceMaintenanceCheckFile(dir, sourceSkillPlanName, f, info, 16<<20)
}
func sourceSkillBytes(ctx context.Context, rootPath, relative string, expected sourceSkillFile) ([]byte, error) {
	dir, e := privatefile.OpenDirectory(rootPath, path.Dir(relative), false)
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	f, e := dir.Open(path.Base(relative), 32<<20)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if before.Mode().Perm()&0077 != 0 {
		return nil, ErrSourceIntegrations
	}
	raw, e := io.ReadAll(io.LimitReader(f, expected.Bytes+1))
	after, ae := f.Stat()
	if e != nil || ae != nil || int64(len(raw)) != expected.Bytes || sourceImportHash(raw) != expected.SHA256 || !sourceMaintenanceSameVersion(before, after) {
		return nil, ErrSourceIntegrations
	}
	return raw, ctx.Err()
}
func (m SourceAccountImporter) stageSourceSkillOriginals(ctx context.Context, q SourceReadRequest, p sourceAccountIntent, sha string) error {
	plan, e := m.sourceSkillSelection(ctx, q, p, sha)
	if e != nil {
		return e
	}
	dir, e := m.skillPlanDirectory()
	if e != nil {
		return e
	}
	defer dir.Close()
	found, e := m.readSkillPlan(dir, plan)
	if e != nil {
		return e
	}
	if !found {
		// No existing unclaimed version directory may be adopted, even when its
		// bytes happen to match. After this sealed plan, exact copies may resume.
		for _, f := range plan.Files {
			exists, e := privatefile.DirectoryExists(m.Store.root, path.Dir(f.Target))
			if e != nil {
				return e
			}
			if exists {
				return ErrSourceIntegrations
			}
		}
		sealed := plan
		sealed.Proof, e = m.Reader.TargetCipher.Encrypt("FPL-SOURCE-SKILL-ORIGINALS-v1:" + sourceImportHash(sourceSkillPlanBody(plan)))
		if e != nil {
			return e
		}
		raw, e := jsonio.Bytes(sealed)
		if e != nil {
			return e
		}
		if e = sourceMaintenanceWriteExclusive(dir, sourceSkillPlanName, raw); e != nil {
			return e
		}
	}
	for _, file := range plan.Files {
		if e = m.Reader.checkSourceBinding(ctx, SourceImportBinding(p.Body.Binding)); e != nil {
			return e
		}
		raw, e := sourceSkillBytes(ctx, q.Business.SnapshotRoot, file.Source, file)
		if e != nil {
			return e
		}
		target, e := privatefile.OpenDirectory(m.Store.root, path.Dir(file.Target), true)
		if e != nil {
			return e
		}
		_, e = target.Replace(ctx, path.Base(file.Target), bytes.NewReader(raw), file.Bytes, func(current *os.File) error {
			if current == nil {
				return m.Reader.checkSourceBinding(ctx, SourceImportBinding(p.Body.Binding))
			}
			existing, e := io.ReadAll(io.LimitReader(current, file.Bytes+1))
			if e != nil || int64(len(existing)) != file.Bytes || sourceImportHash(existing) != file.SHA256 {
				return ErrSourceIntegrations
			}
			return nil
		})
		target.Close()
		if e != nil {
			return e
		}
	}
	return m.verifySourceSkillOriginals(ctx, q, p, sha)
}
func (m SourceAccountImporter) verifySourceSkillOriginals(ctx context.Context, q SourceReadRequest, p sourceAccountIntent, sha string) error {
	plan, e := m.sourceSkillSelection(ctx, q, p, sha)
	if e != nil {
		return e
	}
	dir, e := m.skillPlanDirectory()
	if e != nil {
		return e
	}
	defer dir.Close()
	found, e := m.readSkillPlan(dir, plan)
	if e != nil {
		return e
	}
	if !found {
		return ErrSourceIntegrations
	}
	for _, file := range plan.Files {
		if _, e = sourceSkillBytes(ctx, m.Store.root, file.Target, file); e != nil {
			return e
		}
	}
	if e = m.verifySkillTree(ctx, plan); e != nil {
		return e
	}
	return m.Reader.checkSourceBinding(ctx, SourceImportBinding(p.Body.Binding))
}

func (m SourceAccountImporter) verifySkillTree(ctx context.Context, plan sourceSkillPlan) error {
	const prefix = "accounts/local-owner/integrations/skills"
	files := map[string]sourceSkillFile{}
	dirs := map[string]bool{}
	for _, f := range plan.Files {
		rel := strings.TrimPrefix(f.Target, prefix+"/")
		files[rel] = f
		for p := path.Dir(rel); p != "."; p = path.Dir(p) {
			dirs[p] = true
		}
	}
	root, e := privatefile.OpenDirectory(m.Store.root, prefix, false)
	if e != nil {
		return e
	}
	defer root.Close()
	var walk func(*privatefile.Directory, string) error
	count := 0
	walk = func(d *privatefile.Directory, base string) error {
		names, e := d.Names()
		if e != nil {
			return e
		}
		for _, n := range names {
			rel := path.Join(base, n)
			if _, ok := files[rel]; ok {
				f, e := d.Open(n, 32<<20)
				if e != nil {
					return e
				}
				f.Close()
				count++
				continue
			}
			if !dirs[rel] {
				return ErrSourceIntegrations
			}
			child, e := d.Child(n, false)
			if e != nil {
				return e
			}
			e = walk(child, rel)
			child.Close()
			if e != nil {
				return e
			}
		}
		return ctx.Err()
	}
	if e = walk(root, ""); e != nil {
		return e
	}
	if count != len(plan.Files) {
		return ErrSourceIntegrations
	}
	return nil
}
