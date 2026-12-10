package custody

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func (s *Store) admit(ctx context.Context, r ImportRequest, binding string, raw []byte) (Receipt, bool, error) {
	created := false
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		var prior string
		err := tx.QueryRowContext(ctx, "SELECT fingerprint FROM custody_imports WHERE owner=? AND request_id=?", r.Owner, r.RequestID).Scan(&prior)
		if err == nil {
			if prior != binding {
				return fault.New(409, "custody_request_conflict", "稳定请求已绑定其他来源事实")
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM custody_imports WHERE owner=? AND asset_id=?)", r.Owner, r.AssetID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return fault.New(409, "custody_alias_conflict", "旧UUID已绑定另一迁入请求")
		}
		if err = writeOne(ctx, tx, "INSERT INTO custody_imports(owner,request_id,asset_id,fingerprint,input,state) VALUES(?,?,?,?,?,'admitted')", r.Owner, r.RequestID, r.AssetID, binding, raw); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return Receipt{}, false, err
	}
	receipt, err := s.stableStatus(ctx, r.Owner, r.RequestID)
	return receipt, created, err
}

type storedBlob struct {
	id    string
	bytes int64
}

func (s *Store) blob(ctx context.Context, owner, sha string) (storedBlob, error) {
	var b storedBlob
	err := s.db.QueryRowContext(ctx, "SELECT asset_id,byte_size FROM custody_blobs WHERE owner=? AND sha256=?", owner, sha).Scan(&b.id, &b.bytes)
	return b, err
}

// Import can prepare bytes only when it creates a new durable import identity.
// Duplicate/unknown receipts never reacquire a lease or read the supplied FD.
func (s *Store) Import(ctx context.Context, input ImportRequest, source *os.File) (Receipt, error) {
	return s.importOriginal(ctx, input, source, false)
}

func (s *Store) importOriginal(ctx context.Context, input ImportRequest, source *os.File, quarantine bool) (Receipt, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Receipt{}, os.ErrClosed
	}
	r, binding, raw, err := input.freeze()
	if err != nil {
		return Receipt{}, err
	}
	if s.uncertain.Load() {
		prior, err := s.stableStatus(ctx, r.Owner, r.RequestID)
		if err == nil && prior.Fingerprint != binding {
			return Receipt{}, fault.New(409, "custody_request_conflict", "稳定请求已绑定其他来源事实")
		}
		return s.importReceipt(ctx, r, prior, quarantine, err)
	}
	receipt, created, err := s.admit(ctx, r, binding, raw)
	if err != nil || !created {
		return s.importReceipt(ctx, r, receipt, quarantine, err)
	}

	return s.importAdmitted(ctx, r, binding, source, quarantine, nil)
}

// The caller holds the component lifetime guard. Admission never grants another
// copy on retry; only the new admission or an explicit one-use permit gets here.
func (s *Store) importAdmitted(ctx context.Context, r ImportRequest, binding string, source *os.File, quarantine bool, continuation func() error) (receipt Receipt, err error) {
	receipt = Receipt{Owner: r.Owner, RequestID: r.RequestID, AssetID: r.AssetID, Fingerprint: binding, State: "admitted", MigrationHold: true}
	release, err := s.blobs.Acquire(ctx, r.Owner+":"+r.SHA256)
	if err != nil {
		return receipt, err
	}
	defer release()
	if continuation != nil {
		if err = continuation(); err != nil {
			return receipt, err
		}
	}
	if err := s.pendingBlob(ctx, r); err != nil {
		return receipt, err
	}
	prior, err := s.blob(ctx, r.Owner, r.SHA256)
	if err != nil && err != sql.ErrNoRows {
		return receipt, err
	}
	var staged *assets.PreparedOriginal
	var physical assets.Asset
	if err == nil {
		if prior.bytes != r.ByteSize {
			return receipt, fault.New(409, "custody_blob_conflict", "同摘要原件长度不符")
		}
		file, record, openErr := s.originals.Content(ctx, r.Owner, prior.id)
		if openErr != nil {
			return receipt, openErr
		}
		checkErr := func() error {
			opaque, e := archiveBlobPolicy(ctx, s.db, r.Owner, r.SHA256, prior.id, record.Kind)
			if e != nil {
				return e
			}
			if !quarantine && opaque {
				return fault.New(403, "custody_archive_only", "严格导入不能复用未验证的隔离原件")
			}
			verify := verifySource
			if quarantine {
				verify = verifySourceBytes
			}
			if e = verify(ctx, source, r); e != nil {
				return e
			}
			return verify(ctx, file, r)
		}()
		if err = errors.Join(checkErr, file.Close()); err != nil {
			return receipt, err
		}
	} else {
		request := assets.OriginalRequest{Owner: r.Owner, RequestID: r.RequestID, Filename: r.Filename, MIME: r.MIME, SHA256: r.SHA256, ByteSize: r.ByteSize, MaxBytes: r.MaxBytes}
		if quarantine {
			staged, err = s.originals.PrepareQuarantinedOriginal(ctx, request, source)
		} else {
			staged, err = s.originals.PrepareOriginal(ctx, request, source)
		}
		if err != nil {
			return receipt, err
		}
		defer staged.Close()
		physical = staged.Record()
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if err := writeOne(ctx, tx, "UPDATE custody_imports SET state='prepared',stage_asset_id=?,stage_storage_key=? WHERE owner=? AND request_id=? AND fingerprint=? AND state='admitted'", physical.ID, physical.StorageKey, r.Owner, r.RequestID, binding); err != nil {
			return err
		}
		return updateResumeState(ctx, tx, r, binding, "copying", "prepared")
	})
	if err != nil {
		return receipt, err
	} // no guessing about a lost preparation acknowledgement
	receipt = Receipt{Owner: r.Owner, RequestID: r.RequestID, AssetID: r.AssetID, Fingerprint: binding, State: "committed", Blob: Blob{r.Owner, r.SHA256, r.ByteSize}, MigrationHold: true}
	aliasRaw, err := json.Marshal(r.alias())
	if err != nil {
		return receipt, err
	}
	receiptRaw, err := json.Marshal(receipt)
	if err != nil {
		return Receipt{}, err
	}
	if s.beforePublish != nil {
		s.beforePublish()
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if staged != nil {
			if err := writeOne(ctx, tx, `INSERT INTO visual_assets(id,owner_user_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,0,?,?)`, physical.ID, physical.OwnerID, physical.OriginalFilename, physical.DisplayName, physical.StorageKey, physical.StorageVersion, physical.Kind, physical.MIMEType, physical.ByteSize, physical.CreatedAt, physical.UpdatedAt); err != nil {
				return err
			}
			if err := writeOne(ctx, tx, "INSERT INTO custody_blobs(owner,sha256,asset_id,byte_size) VALUES(?,?,?,?)", r.Owner, r.SHA256, physical.ID, r.ByteSize); err != nil {
				return err
			}
		}
		if quarantine {
			id := prior.id
			if staged != nil {
				id = physical.ID
			}
			if err := recordArchivePolicy(ctx, tx, r.Owner, r.SHA256, id); err != nil {
				return err
			}
		}
		if err := writeOne(ctx, tx, "INSERT INTO custody_aliases(owner,asset_id,blob_sha256,value) VALUES(?,?,?,?)", r.Owner, r.AssetID, r.SHA256, aliasRaw); err != nil {
			return err
		}
		if err := writeOne(ctx, tx, "INSERT INTO custody_holds(owner,asset_id,kind,manifest_sha256,request_id) VALUES(?,?,'migration',?,?)", r.Owner, r.AssetID, r.Source.ManifestSHA256, r.RequestID); err != nil {
			return err
		}
		if err := writeOne(ctx, tx, "UPDATE custody_imports SET state='committed',receipt=? WHERE owner=? AND request_id=? AND fingerprint=? AND state='prepared'", receiptRaw, r.Owner, r.RequestID, binding); err != nil {
			return err
		}
		return updateResumeState(ctx, tx, r, binding, "prepared", "committed")
	})
	if err == nil && s.afterCommit != nil {
		err = s.afterCommit()
	}
	if err != nil {
		var unknown *sqlite.CommitError
		if errors.As(err, &unknown) {
			s.uncertain.Store(true)
		} else {
			if staged != nil {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				err = errors.Join(err, staged.DiscardKnownRollback(cleanup))
				cancel()
			}
			saveErr := s.transaction(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
				return writeOne(context.WithoutCancel(ctx), tx, "UPDATE custody_imports SET state='rolled_back' WHERE owner=? AND request_id=? AND fingerprint=? AND state='prepared'", r.Owner, r.RequestID, binding)
			})
			err = errors.Join(err, saveErr)
		}
		actual, readErr := s.stableStatus(context.WithoutCancel(ctx), r.Owner, r.RequestID)
		if readErr == nil {
			return actual, err
		}
		return Receipt{Owner: r.Owner, RequestID: r.RequestID, AssetID: r.AssetID, Fingerprint: binding, State: "prepared", MigrationHold: true}, errors.Join(err, readErr)
	}
	if staged != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = staged.Committed(cleanup)
		cancel()
	}
	return receipt, err
}

// Retained preparations never authorize another physical copy after restart.
func (s *Store) pendingBlob(ctx context.Context, r ImportRequest) error {
	rows, err := s.db.QueryContext(ctx, "SELECT input,fingerprint FROM custody_imports WHERE owner=? AND request_id<>? AND state='prepared' AND stage_asset_id<>''", r.Owner, r.RequestID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var binding string
		if err = rows.Scan(&raw, &binding); err != nil {
			return err
		}
		var prior ImportRequest
		if digest(raw) != binding || json.Unmarshal(raw, &prior) != nil {
			return invalid("已有准备证据无法核对")
		}
		if _, actual, _, err := prior.freeze(); err != nil || actual != binding {
			return invalid("已有准备证据摘要无法核对")
		}
		if prior.SHA256 == r.SHA256 {
			return fault.New(409, "custody_unconfirmed", "同摘要原件已有未确认准备，不能复制或重放")
		}
	}
	return rows.Err()
}
