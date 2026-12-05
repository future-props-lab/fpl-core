package taskstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const sourceSettingsReceiptKey = "_go_source_settings_import_v1"
const sourceSettingsArchiveKey = "_go_source_settings_archive_v1"

type SourceSettingsInput struct {
	Binding       SourceCatalogBinding
	Values        map[string]json.RawMessage
	ArchiveSHA256 string
}

func (SourceSettingsInput) MarshalJSON() ([]byte, error) { return nil, sourceConfigsInvalid() }
func (SourceSettingsInput) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private source account settings>")
}

type SourceSettingsReceipt struct {
	State         string `json:"state"`
	InputSHA256   string `json:"input_sha256"`
	ValuesSHA256  string `json:"values_sha256"`
	ArchiveSHA256 string `json:"archive_sha256"`
}
type sourceSettingsRecord struct {
	Version int                     `json:"version"`
	Kind    string                  `json:"kind"`
	Binding sourceConfigWireBinding `json:"binding"`
	Receipt SourceSettingsReceipt   `json:"receipt"`
}

func sourceSettingsSnapshot(in SourceSettingsInput) (sourceSettingsRecord, json.RawMessage, json.RawMessage, error) {
	fp, err := in.Binding.Fingerprint()
	if err != nil || !sourceConfigSHA(in.ArchiveSHA256) || in.Values == nil {
		return sourceSettingsRecord{}, nil, nil, sourceConfigsInvalid()
	}
	for k, v := range in.Values {
		if k != "temporary_upload_url" && k != "autodl_temporary_upload_url" {
			return sourceSettingsRecord{}, nil, nil, sourceConfigsInvalid()
		}
		var text string
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) || json.Unmarshal(v, &text) != nil {
			return sourceSettingsRecord{}, nil, nil, sourceConfigsInvalid()
		}
	}
	values, err := jsonio.Bytes(in.Values)
	if err != nil {
		return sourceSettingsRecord{}, nil, nil, sourceConfigsInvalid()
	}
	archive, _ := jsonio.Bytes(struct {
		SHA      string `json:"archive_sha256"`
		Manifest string `json:"manifest_sha256"`
		Config   string `json:"config_sha256"`
	}{in.ArchiveSHA256, in.Binding.ManifestSHA256, in.Binding.CredentialsSHA256})
	input, _ := jsonio.Bytes(struct{ Binding, Values, Archive string }{fp, sourceConfigHash(values), in.ArchiveSHA256})
	r := SourceSettingsReceipt{"committed", sourceConfigHash(input), sourceConfigHash(values), in.ArchiveSHA256}
	return sourceSettingsRecord{1, "source-settings-import", sourceConfigWireBinding(in.Binding), r}, values, archive, nil
}
func sourceSettingsStored(ctx context.Context, q sourceConfigQuery, want sourceSettingsRecord, values, archive json.RawMessage) (bool, error) {
	var rev int64
	var raw string
	err := q.QueryRowContext(ctx, `SELECT revision,value FROM configs WHERE id=?`, sourceSettingsReceiptKey).Scan(&rev, &raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	expected, _ := jsonio.Bytes(want)
	if rev != 0 || raw != string(expected) {
		return false, sourceConfigsInvalid()
	}
	for key, v := range map[string]json.RawMessage{"settings": values, sourceSettingsArchiveKey: archive} {
		if err = q.QueryRowContext(ctx, `SELECT revision,value FROM configs WHERE id=?`, key).Scan(&rev, &raw); err != nil || rev != 0 || raw != string(v) {
			return false, sourceConfigsInvalid()
		}
	}
	return true, nil
}

// ImportSourceSettingsOnce touches only one account's fixed settings object,
// archive fingerprint and receipt. Existing Models rows are neither replaced
// nor required empty. No source machine path, secret or enable bit is accepted.
func (s *Store) ImportSourceSettingsOnce(ctx context.Context, input SourceSettingsInput) (SourceSettingsReceipt, error) {
	if s == nil || s.db == nil {
		return SourceSettingsReceipt{}, sourceConfigsInvalid()
	}
	want, values, archive, err := sourceSettingsSnapshot(input)
	if err != nil {
		return SourceSettingsReceipt{}, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		done, err := sourceSettingsStored(ctx, tx, want, values, archive)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM configs WHERE id IN (?,?)`, sourceSettingsArchiveKey, sourceSettingsReceiptKey).Scan(&count); err != nil || count != 0 {
			return sourceConfigsInvalid()
		}
		var rev int64
		var prior string
		err = tx.QueryRowContext(ctx, `SELECT revision,value FROM configs WHERE id='settings'`).Scan(&rev, &prior)
		switch err {
		case sql.ErrNoRows:
			if r, e := tx.ExecContext(ctx, `INSERT INTO configs(id,revision,value) VALUES('settings',0,?)`, string(values)); e != nil {
				return e
			} else {
				n, e := r.RowsAffected()
				if e != nil || n != 1 {
					return sourceConfigsInvalid()
				}
			}
		case nil:
			var obj map[string]json.RawMessage
			if rev != 0 || json.Unmarshal([]byte(prior), &obj) != nil || obj == nil || len(obj) != 0 {
				return sourceConfigsInvalid()
			}
			r, e := tx.ExecContext(ctx, `UPDATE configs SET value=? WHERE id='settings' AND revision=0 AND value=?`, string(values), prior)
			if e != nil {
				return e
			}
			n, e := r.RowsAffected()
			if e != nil || n != 1 {
				return sourceConfigsInvalid()
			}
		default:
			return err
		}
		raw, _ := jsonio.Bytes(want)
		for key, v := range map[string]json.RawMessage{sourceSettingsArchiveKey: archive, sourceSettingsReceiptKey: raw} {
			r, e := tx.ExecContext(ctx, `INSERT INTO configs(id,revision,value) VALUES(?,0,?)`, key, string(v))
			if e != nil {
				return e
			}
			n, e := r.RowsAffected()
			if e != nil || n != 1 {
				return sourceConfigsInvalid()
			}
		}
		done, err = sourceSettingsStored(ctx, tx, want, values, archive)
		if err != nil {
			return err
		}
		if !done {
			return sourceConfigsInvalid()
		}
		return nil
	})
	if err != nil {
		r := want.Receipt
		r.State = "unconfirmed"
		return r, err
	}
	return want.Receipt, nil
}
