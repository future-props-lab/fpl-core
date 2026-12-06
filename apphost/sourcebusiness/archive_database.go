package sourcebusiness

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"os"
	"path/filepath"
	"reflect"
)

// ArchivedDatabaseRequest selects an already preserved, immutable provider tree.
// Receipt must come from the account's verified publication chain. A generated
// Reader manifest is only a transport pin; it grants no independent authority.
type ArchivedDatabaseRequest struct {
	Root              string
	Receipt           TreeArchiveReceipt
	Database, TempDir string
}

// WithArchivedDatabase never opens the archived original with SQLite. Both the
// complete tree and the exact selected DB are verified before/after scratch use.
func WithArchivedDatabase(ctx context.Context, q ArchivedDatabaseRequest, read func(*sql.DB, Binding) error) (resultErr error) {
	if read == nil || !treeLocal(q.Database) || q.Receipt.Version != 1 || q.Receipt.State != "preserved_only" || overlap(q.Root, q.TempDir) || overlap(q.TempDir, q.Root) {
		return ErrUnverified
	}
	actual, e := VerifyTree(ctx, q.Root, q.Receipt.PlanSHA256)
	if e != nil || !reflect.DeepEqual(actual, q.Receipt) {
		return ErrUnverified
	}
	raw, e := privatefile.Read(filepath.Join(q.Root, "intent.json"), 64<<20)
	if e != nil {
		return e
	}
	var p treePlan
	if json.Unmarshal(raw, &p) != nil || treePlanSHA(p) != q.Receipt.PlanSHA256 {
		return ErrUnverified
	}
	var selected *treeFile
	for i := range p.Files {
		if p.Files[i].Path == q.Database {
			selected = &p.Files[i]
			break
		}
	}
	if selected == nil {
		return ErrUnverified
	}
	if _, e = privatefile.CheckRoot(q.TempDir); e != nil {
		return e
	}
	manifest, e := os.CreateTemp(q.TempDir, ".archived-db-manifest-*")
	if e != nil {
		return e
	}
	name := manifest.Name()
	defer os.Remove(name)
	body, e := json.Marshal(map[string]any{"files": map[string]any{q.Database: map[string]any{"bytes": selected.Bytes, "sha256": selected.SHA256, "mode": selected.SourceMode}}, "symlinks": map[string]string{}})
	if e != nil {
		manifest.Close()
		return e
	}
	if _, e = manifest.Write(body); e == nil {
		e = manifest.Sync()
	}
	closeErr := manifest.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	request := Request{SnapshotRoot: filepath.Join(q.Root, "files"), Manifest: FileEvidence{Path: name, Bytes: int64(len(body)), SHA256: archiveDatabaseHash(body)}, Database: FileEvidence{Path: filepath.Join(q.Root, "files", q.Database), Bytes: selected.Bytes, SHA256: selected.SHA256}, TempDir: q.TempDir}
	e = (Reader{Contract: Contract{Provider: p.Provider, SourceRevision: p.SourceRevision, DatabasePath: q.Database, MaximumBytes: 16 << 30}}).WithVerifiedDatabase(ctx, request, read)
	if e != nil {
		return e
	}
	final, e := VerifyTree(ctx, q.Root, q.Receipt.PlanSHA256)
	if e != nil || !reflect.DeepEqual(final, q.Receipt) {
		return ErrUnverified
	}
	return nil
}

func archiveDatabaseHash(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
