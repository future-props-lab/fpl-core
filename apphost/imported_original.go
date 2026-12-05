package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/apphost/assets"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/privatefile"
	"github.com/google/uuid"
)

// ImportedOriginalCore is implemented by the public Core client. It preserves
// the requesting browser/plugin's original app-audience session; no replacement
// session, physical custody path or sibling store is accepted here.
type ImportedOriginalCore interface {
	ApplicationID() string
	CopySourceOriginal(context.Context, string, protocol.SourceOriginal, int64, io.Writer) error
}

// ImportedOriginalReference is returned only after the application verifies its
// own committed import receipt and immutable baseline against its current row.
// Metadata read from Core alone is not an application binding or activation.
type ImportedOriginalReference struct {
	Asset    assets.Asset
	Original protocol.SourceOriginal
}
type ImportedOriginalBinding func(context.Context, string, string) (ImportedOriginalReference, error)

// ImportedOriginalReader implements assets.ImportedOriginals. The provider owns
// Binding and explicitly installs this view during application assembly. TempRoot
// must be an existing private directory; it is never created or discovered.
type ImportedOriginalReader struct {
	Core     ImportedOriginalCore
	Binding  ImportedOriginalBinding
	TempRoot string
	MaxBytes int64
}

func importedOriginalConflict() error {
	return fault.New(409, "imported_original_conflict", "迁入原件与本应用已提交绑定不一致")
}

func (s ImportedOriginalReader) OpenImported(ctx context.Context, expected assets.Asset) (_ *os.File, resultErr error) {
	if s.Core == nil || s.Binding == nil || s.MaxBytes <= 0 || s.TempRoot == "" {
		return nil, fault.New(503, "imported_original_unavailable", "迁入原件读取端口未完整连接")
	}
	p, err := Current(ctx)
	if err != nil {
		return nil, err
	}
	if p.OwnerID == "" || p.OwnerID != expected.OwnerID || p.Token == "" {
		return nil, fault.New(403, "forbidden", "迁入原件需要当前应用的原账号会话")
	}
	if err = p.Refresh(ctx); err != nil {
		return nil, err
	}
	check := func() (ImportedOriginalReference, error) {
		v, err := s.Binding(ctx, p.OwnerID, expected.ID)
		if err != nil {
			return v, err
		}
		if expected.StorageVersion != assets.ImportedStorageVersion || v.Asset != expected ||
			v.Original.Validate(s.Core.ApplicationID(), expected.ID, s.MaxBytes) != nil ||
			v.Original.Filename != expected.OriginalFilename || v.Original.MIME != expected.MIMEType || v.Original.ByteSize != expected.ByteSize {
			return ImportedOriginalReference{}, importedOriginalConflict()
		}
		return v, nil
	}
	binding, err := check()
	if err != nil {
		return nil, err
	}
	canonical, err := privatefile.CheckRoot(s.TempRoot)
	if err != nil {
		return nil, fault.New(503, "imported_original_unavailable", "迁入原件临时目录不可用")
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, fault.New(503, "imported_original_unavailable", "迁入原件临时目录权限无效")
	}
	name := ".imported-original-" + uuid.NewString()
	f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, f.Close())
		}
	}()
	// Remove the exclusive temporary name before any remote bytes arrive. Only
	// the request-owned FD survives; cancellation/crash never leaves a cache or
	// an authoritative partial original for a later request to adopt.
	if err = root.Remove(name); err != nil {
		return nil, err
	}
	hash := sha256.New()
	writer := &importedOriginalWriter{out: io.MultiWriter(f, hash), remaining: expected.ByteSize}
	if err = s.Core.CopySourceOriginal(ctx, p.Token, binding.Original, s.MaxBytes, writer); err != nil {
		return nil, err
	}
	if writer.remaining != 0 || hex.EncodeToString(hash.Sum(nil)) != binding.Original.SHA256 {
		return nil, importedOriginalConflict()
	}
	if err = p.Refresh(ctx); err != nil {
		return nil, err
	}
	actual, err := check()
	if err != nil {
		return nil, err
	}
	if actual != binding {
		return nil, importedOriginalConflict()
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return f, nil
}

type importedOriginalWriter struct {
	out       io.Writer
	remaining int64
}

func (w *importedOriginalWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, importedOriginalConflict()
	}
	n, err := w.out.Write(p)
	w.remaining -= int64(n)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}
