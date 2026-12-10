package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/internal/lockset"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

const sourceArchiveMaximum int64 = 8 << 30
const sourceArchiveMagic = "FPL-INTEGRATIONS-TYPED\x00\x01"

var sourceMaintenanceLocks lockset.Locker

type SourceMaintenanceEvidence struct {
	SourceRevision, ManifestSHA256, DatabaseSHA256 string
	DatabaseBytes                                  int64
}
type SourceMaintenanceScope struct {
	Source    SourceMaintenanceEvidence
	KeyDomain string
}

func (SourceMaintenanceScope) MarshalJSON() ([]byte, error) { return nil, ErrSourceIntegrations }
func (SourceMaintenanceScope) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private integrations maintenance scope>")
}

type SourceMaintenanceArchive struct {
	Root             string
	Cipher           *secrets.Cipher
	CheckMaintenance func(context.Context, SourceMaintenanceScope) error
}

func (SourceMaintenanceArchive) MarshalJSON() ([]byte, error) { return nil, ErrSourceIntegrations }
func (SourceMaintenanceArchive) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private integrations maintenance archive>")
}

type sourceMaintenanceManifest struct {
	Version                              int
	Source                               SourceMaintenanceEvidence
	KeyDomain, CipherSHA256, PlainSHA256 string
	Bytes, Frames                        int64
	Tables                               map[string]int64
}
type SourceMaintenanceReceipt struct {
	archive  SourceMaintenanceArchive
	scope    SourceMaintenanceScope
	key, sha string
}

func (SourceMaintenanceReceipt) MarshalJSON() ([]byte, error) { return nil, ErrSourceIntegrations }
func (*SourceMaintenanceReceipt) UnmarshalJSON([]byte) error  { return ErrSourceIntegrations }
func (SourceMaintenanceReceipt) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private confirmed integrations archive>")
}

type SourceMaintenanceSummary struct {
	SHA256       string `json:"sha256"`
	Bytes        int64  `json:"bytes"`
	Tables, Rows int64
}

func (r SourceMaintenanceReceipt) Verify(ctx context.Context) (SourceMaintenanceSummary, error) {
	scope, e := r.archive.scope(r.scope.Source)
	if e != nil || scope != r.scope || r.key != sourceMaintenanceKey(scope.Source) || !sourceImportSHA(r.sha) {
		return SourceMaintenanceSummary{}, ErrSourceIntegrations
	}
	if e = r.archive.CheckMaintenance(ctx, scope); e != nil {
		return SourceMaintenanceSummary{}, e
	}
	root, e := openSourceMaintenanceRoot(r.archive.Root)
	if e != nil {
		return SourceMaintenanceSummary{}, e
	}
	defer root.Close()
	component, e := sourceMaintenanceChild(root, r.key)
	if e != nil {
		return SourceMaintenanceSummary{}, e
	}
	defer component.Close()
	m, sha, e := readSourceMaintenanceArchive(ctx, component, r.archive.Cipher, scope)
	if e != nil || sha != r.sha {
		return SourceMaintenanceSummary{}, ErrSourceIntegrations
	}
	if e = sourceMaintenanceRootCurrent(root, r.archive.Root); e != nil {
		return SourceMaintenanceSummary{}, e
	}
	if e = r.archive.CheckMaintenance(ctx, scope); e != nil {
		return SourceMaintenanceSummary{}, e
	}
	var rows int64
	for _, n := range m.Tables {
		rows += n
	}
	return SourceMaintenanceSummary{r.sha, m.Bytes, int64(len(m.Tables)), rows}, nil
}
func (a SourceMaintenanceArchive) scope(source SourceMaintenanceEvidence) (SourceMaintenanceScope, error) {
	if a.CheckMaintenance == nil || source.SourceRevision != SourceIntegrationsRevision || !sourceImportSHA(source.ManifestSHA256) || !sourceImportSHA(source.DatabaseSHA256) || source.DatabaseBytes <= 0 || source.DatabaseBytes > 2<<30 {
		return SourceMaintenanceScope{}, ErrSourceIntegrations
	}
	domain, e := a.Cipher.SourceImportDomain()
	if e != nil {
		return SourceMaintenanceScope{}, ErrSourceIntegrations
	}
	return SourceMaintenanceScope{source, domain}, nil
}
func sourceMaintenanceKey(s SourceMaintenanceEvidence) string {
	b, _ := jsonio.Bytes(s)
	return ".source-integrations-" + sourceImportHash(b)
}
func sourceMaintenanceInside(root, path string) bool {
	r, e := filepath.Rel(root, path)
	return e != nil || r == "." || r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

// Write confirms one complete, separately encrypted all-owner archive. It never
// decrypts source integration credentials, creates a user-readable history, or
// changes source/target account tables. An incomplete existing component blocks.
func (a SourceMaintenanceArchive) Write(ctx context.Context, reader SourceAccountReader, q SourceReadRequest) (SourceMaintenanceReceipt, error) {
	b, e := reader.sourceBinding(ctx, q)
	if e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	scope, e := a.scope(SourceMaintenanceEvidence{b.SourceRevision, b.ManifestSHA256, b.DatabaseSHA256, q.Business.Database.Bytes})
	if e != nil || scope.KeyDomain == b.TargetKeyDomain {
		return SourceMaintenanceReceipt{}, ErrSourceIntegrations
	}
	if sourceMaintenanceInside(q.Business.SnapshotRoot, a.Root) || sourceMaintenanceInside(a.Root, q.Business.SnapshotRoot) {
		return SourceMaintenanceReceipt{}, ErrSourceIntegrations
	}
	if e = a.CheckMaintenance(ctx, scope); e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	unlock, e := sourceMaintenanceLocks.Acquire(ctx, a.Root)
	if e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	defer unlock()
	root, e := openSourceMaintenanceRoot(a.Root)
	if e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	defer root.Close()
	key := sourceMaintenanceKey(scope.Source)
	if _, e = root.Lstat(key); e == nil {
		component, e := sourceMaintenanceChild(root, key)
		if e != nil {
			return SourceMaintenanceReceipt{}, e
		}
		defer component.Close()
		_, sha, e := readSourceMaintenanceArchive(ctx, component, a.Cipher, scope)
		if e != nil {
			return SourceMaintenanceReceipt{}, e
		}
		// A retained receipt proves old bytes; a new Write also verifies that this
		// request still names the complete approved frozen source.
		if e = sourceMaintenanceVerifySource(ctx, reader, q, nil); e != nil {
			return SourceMaintenanceReceipt{}, e
		}
		r := SourceMaintenanceReceipt{a, scope, key, sha}
		_, e = r.Verify(ctx)
		return r, e
	} else if !os.IsNotExist(e) {
		return SourceMaintenanceReceipt{}, ErrSourceIntegrations
	}
	if e = root.Mkdir(key, 0700); e != nil {
		return SourceMaintenanceReceipt{}, ErrSourceIntegrations
	}
	component, e := sourceMaintenanceChild(root, key)
	if e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	defer component.Close()
	intent, _ := jsonio.Bytes(struct {
		Version   int
		Source    SourceMaintenanceEvidence
		KeyDomain string
	}{1, scope.Source, scope.KeyDomain})
	if e = sourceMaintenanceWriteExclusive(component, "intent.json", intent); e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	f, e := sourceMaintenanceCreate(component, "facts.enc")
	if e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	w, e := newSourceArchiveWriter(f, a.Cipher, scope)
	if e == nil {
		e = sourceMaintenanceVerifySource(ctx, reader, q, func(db *sql.DB) error { return writeSourceTypedArchive(ctx, db, w) })
	}
	// Seal only after Reader's final source verification and fresh maintenance
	// authority. The authenticated prefix hash prevents a filesystem writer from
	// reordering/repeating Fernet chunks and forging the plaintext receipt.
	if e == nil {
		e = sourceMaintenanceRootCurrent(root, a.Root)
	}
	if e == nil {
		e = a.CheckMaintenance(ctx, scope)
	}
	if e == nil {
		e = w.seal()
	}
	if e == nil {
		e = w.finish()
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if e != nil || syncErr != nil || closeErr != nil {
		return SourceMaintenanceReceipt{}, errors.Join(e, syncErr, closeErr)
	}
	if e = sourceMaintenanceRootCurrent(root, a.Root); e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	if e = a.CheckMaintenance(ctx, scope); e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	m := sourceMaintenanceManifest{1, scope.Source, scope.KeyDomain, w.cipherSHA(), w.plainSHA(), w.bytes, w.frames, cloneSourceCounts(w.tables)}
	raw, _ := jsonio.Bytes(m)
	if e = sourceMaintenanceWriteExclusive(component, "receipt.json", raw); e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	if e = sourceMaintenanceSync(component); e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	if e = sourceMaintenanceSync(root); e != nil {
		return SourceMaintenanceReceipt{}, e
	}
	r := SourceMaintenanceReceipt{a, scope, key, sourceImportHash(raw)}
	_, e = r.Verify(ctx)
	return r, e
}
func sourceMaintenanceVerifySource(ctx context.Context, r SourceAccountReader, q SourceReadRequest, visit func(*sql.DB) error) error {
	b, e := r.sourceBinding(ctx, q)
	if e != nil {
		return e
	}
	rd := sourcebusiness.Reader{Contract: sourcebusiness.Contract{Provider: "integrations", SourceRevision: SourceIntegrationsRevision, DatabasePath: SourceIntegrationsPath, MaximumBytes: 2 << 30}}
	e = rd.WithVerifiedDatabase(ctx, q.Business, func(db *sql.DB, proof sourcebusiness.Binding) error {
		if proof.Validate() != nil {
			return ErrSourceIntegrations
		}
		if _, e := checkSourceIntegrationSchema(ctx, db); e != nil {
			return e
		}
		if visit != nil {
			if e := visit(db); e != nil {
				return e
			}
		}
		return r.checkSourceBinding(ctx, b)
	})
	if e != nil {
		return e
	}
	return r.checkSourceBinding(ctx, b)
}
