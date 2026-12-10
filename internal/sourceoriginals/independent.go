package sourceoriginals

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type IndependentIndex struct {
	Version                              int
	Account, Application, ProviderSHA256 string
	Originals                            []protocol.SourceOriginal
}
type IndependentReceipt struct {
	IndexSHA256 string
	Originals   int
	Bytes       int64
}
type PublishedOriginalSource interface {
	Metadata(context.Context, string) (protocol.SourceOriginal, error)
	Copy(context.Context, protocol.SourceOriginal, io.Writer) error
}
type selectedOriginalSource interface {
	CopySelected(context.Context, string, string, int64, io.Writer) (protocol.SourceOriginal, error)
}
type independent struct {
	root     string
	index    IndependentIndex
	expected map[string]protocol.SourceOriginal
	check    func(context.Context) error
}

func independentError() error {
	return fmt.Errorf("独立原件与已发布来源证明不符；未提供替代素材")
}
func independentSHA(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }

// PreserveIndependent copies only originals already authorized by the published
// provider. The SDK checks fresh source authority and full bytes on each copy.
// No source database is opened and no new custody projection is manufactured.
func PreserveIndependent(ctx context.Context, root string, p publication.Provider, providerSHA string, core PublishedOriginalSource, check func(context.Context) error) (IndependentReceipt, error) {
	if p.Version != 1 || p.State != "verified_stopped" || !knownSourceApplication(p.Application) || p.AccountID == "" || len(p.Originals) > 100000 || len(providerSHA) != 64 || core == nil || check == nil {
		return IndependentReceipt{}, independentError()
	}
	if e := check(ctx); e != nil {
		return IndependentReceipt{}, e
	}
	if _, e := privatefile.CheckRoot(root); e != nil {
		return IndependentReceipt{}, e
	}
	dir, e := privatefile.OpenDirectory(root, "bytes", true)
	if e != nil {
		return IndependentReceipt{}, e
	}
	defer dir.Close()
	index := IndependentIndex{Version: 1, Account: p.AccountID, Application: p.Application, ProviderSHA256: providerSHA, Originals: []protocol.SourceOriginal{}}
	seen := map[string]bool{}
	copied := map[string]bool{}
	var total int64
	for _, original := range p.Originals {
		if seen[original.AssetID] || original.Owner != p.AccountID || original.Application != p.Application || original.ManifestSHA256 != p.Source.ManifestSHA256 {
			return IndependentReceipt{}, independentError()
		}
		seen[original.AssetID] = true
		selected, optimized := core.(selectedOriginalSource)
		var m protocol.SourceOriginal
		valid := func() bool {
			return m.ApplicationID == p.Application && m.AssetID == original.AssetID && m.SHA256 == original.ContentSHA256 && m.ByteSize == original.ByteSize && m.Validate(p.Application, original.AssetID, 64<<30) == nil
		}
		if copied[original.ContentSHA256] || !optimized {
			m, e = core.Metadata(ctx, original.AssetID)
			if e != nil {
				return IndependentReceipt{}, e
			}
			if !valid() {
				return IndependentReceipt{}, independentError()
			}
		}
		if !copied[original.ContentSHA256] {
			// A local temporary FD is never published before the SDK's trailing
			// authority/full-digest checks have succeeded.
			temp, e := os.CreateTemp(root, ".copy-*")
			if e != nil {
				return IndependentReceipt{}, e
			}
			name := temp.Name()
			if optimized {
				m, e = selected.CopySelected(ctx, original.AssetID, original.ContentSHA256, original.ByteSize, temp)
			} else {
				e = core.Copy(ctx, m, temp)
			}
			if e == nil && !valid() {
				e = independentError()
			}
			if e == nil {
				e = temp.Sync()
			}
			if e == nil {
				e = verifyIndependentFile(ctx, temp, m)
			}
			if e == nil {
				_, e = temp.Seek(0, 0)
			}
			if e == nil {
				_, e = dir.Replace(ctx, m.SHA256, temp, m.ByteSize, func(prior *os.File) error {
					if prior == nil {
						return ctx.Err()
					}
					return verifyIndependentFile(ctx, prior, m)
				})
			}
			temp.Close()
			os.Remove(name)
			if e != nil {
				return IndependentReceipt{}, e
			}
			copied[m.SHA256] = true
			total += m.ByteSize
		}
		index.Originals = append(index.Originals, m)
	}
	if e = check(ctx); e != nil {
		return IndependentReceipt{}, e
	}
	raw, e := json.Marshal(index)
	if e != nil {
		return IndependentReceipt{}, e
	}
	if e = privatefile.Write(filepath.Join(root, "index.json"), raw); e != nil {
		return IndependentReceipt{}, e
	}
	return IndependentReceipt{independentSHA(raw), len(index.Originals), total}, nil
}

func verifyIndependentFile(ctx context.Context, file *os.File, m protocol.SourceOriginal) error {
	before, e := file.Stat()
	if e != nil || before.Size() != m.ByteSize {
		return independentError()
	}
	if _, e = mediafile.ValidatePreservedOriginalReader(ctx, m.Filename, m.MIME, file, m.ByteSize, 64<<30); e != nil {
		return e
	}
	h := sha256.New()
	buffer := make([]byte, 64<<10)
	r := io.NewSectionReader(file, 0, m.ByteSize+1)
	var n int64
	for {
		if e = ctx.Err(); e != nil {
			return e
		}
		count, readErr := r.Read(buffer)
		if count > 0 {
			h.Write(buffer[:count])
			n += int64(count)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	after, e := file.Stat()
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.ModTime() != after.ModTime() || n != m.ByteSize || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return independentError()
	}
	return nil
}

// OpenIndependent verifies the sealed index and all required file identities.
// Every actual read then revalidates full bytes and current account authority.
func OpenIndependent(ctx context.Context, root, expectedSHA, account, application, providerSHA string, check func(context.Context) error) (Service, error) {
	raw, e := privatefile.Read(filepath.Join(root, "index.json"), 64<<20)
	if e != nil {
		return Service{}, e
	}
	var index IndependentIndex
	if check == nil || independentSHA(raw) != expectedSHA || json.Unmarshal(raw, &index) != nil || index.Version != 1 || index.Account != account || index.Application != application || index.ProviderSHA256 != providerSHA || !knownSourceApplication(application) || len(index.Originals) > 100000 {
		return Service{}, independentError()
	}
	r := &independent{root: root, index: index, expected: map[string]protocol.SourceOriginal{}, check: check}
	dir, e := privatefile.OpenDirectory(root, "bytes", false)
	if e != nil {
		return Service{}, e
	}
	defer dir.Close()
	for _, m := range index.Originals {
		if m.Validate(application, m.AssetID, 64<<30) != nil || r.expected[m.AssetID].AssetID != "" {
			return Service{}, independentError()
		}
		file, e := dir.Open(m.SHA256, m.ByteSize)
		if e != nil {
			return Service{}, e
		}
		info, e := file.Stat()
		file.Close()
		if e != nil || info.Size() != m.ByteSize {
			return Service{}, independentError()
		}
		r.expected[m.AssetID] = m
	}
	if e = check(ctx); e != nil {
		return Service{}, e
	}
	return Service{MaxBytes: 64 << 30, OpenIndependent: r.open}, nil
}
func (r *independent) open(ctx context.Context, scope Scope, id string) (out Original, resultErr error) {
	m, ok := r.expected[id]
	if !ok || scope.AccountID != r.index.Account || scope.Application != r.index.Application || scope.Authorize == nil {
		return out, independentError()
	}
	fresh := func(ctx context.Context) error {
		if e := r.check(ctx); e != nil {
			return e
		}
		return scope.Authorize(ctx)
	}
	if e := fresh(ctx); e != nil {
		return out, e
	}
	directory, e := privatefile.OpenDirectory(r.root, "bytes", false)
	if e != nil {
		return out, e
	}
	defer directory.Close()
	file, e := directory.Open(m.SHA256, m.ByteSize)
	if e != nil {
		return out, e
	}
	defer func() {
		if resultErr != nil {
			file.Close()
		}
	}()
	if e = verifyIndependentFile(ctx, file, m); e != nil {
		return out, e
	}
	before, e := file.Stat()
	if e != nil {
		return out, e
	}
	if e = fresh(ctx); e != nil {
		return out, e
	}
	return Original{File: file, Metadata: m, Revalidate: func(ctx context.Context) error {
		if e := fresh(ctx); e != nil {
			return e
		}
		raw, e := privatefile.Read(filepath.Join(r.root, "index.json"), 64<<20)
		if e != nil || independentSHA(raw) != independentSHA(mustIndependentJSON(r.index)) {
			return independentError()
		}
		d, e := privatefile.OpenDirectory(r.root, "bytes", false)
		if e != nil {
			return e
		}
		defer d.Close()
		current, e := d.Open(m.SHA256, m.ByteSize)
		if e != nil {
			return e
		}
		defer current.Close()
		now, e := current.Stat()
		if e != nil || !os.SameFile(before, now) || before.Size() != now.Size() || before.ModTime() != now.ModTime() {
			return independentError()
		}
		if e = verifyIndependentFile(ctx, current, m); e != nil {
			return e
		}
		return fresh(ctx)
	}}, nil
}
func mustIndependentJSON(v any) []byte { raw, _ := json.Marshal(v); return raw }
