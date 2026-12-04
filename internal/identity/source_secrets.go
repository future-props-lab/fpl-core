package identity

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/future-props-lab/fpl-core/internal/secrets"
)

func verifyIdentitySecrets(ctx context.Context, db *sql.DB, cipher *secrets.Cipher, owned bool) (int, error) {
	count := 0
	for _, source := range []struct{ table, hash string }{{"management_api_keys", "key_hash"}, {"registration_invite_codes", "code_hash"}} {
		query := "SELECT secret_ciphertext," + source.hash + " FROM " + source.table + " WHERE secret_ciphertext IS NOT NULL"
		if owned && source.table == "registration_invite_codes" {
			query += " AND NOT EXISTS(SELECT 1 FROM identity_go_legacy_invites g WHERE g.invite_id=registration_invite_codes.id AND g.original_digest=registration_invite_codes.code_hash AND registration_invite_codes.secret_ciphertext='')"
		}
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			return count, err
		}
		for rows.Next() {
			var encoded, expected string
			if err := rows.Scan(&encoded, &expected); err != nil {
				rows.Close()
				return count, err
			}
			count++
			if cipher == nil {
				rows.Close()
				return count, fmt.Errorf("身份来源含加密凭据，必须提供原始凭据密钥")
			}
			plain, err := cipher.Decrypt(encoded)
			if err != nil || digest(plain) != expected {
				rows.Close()
				return count, fmt.Errorf("身份凭据无法用原始密钥核对；没有替换或清空原记录")
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return count, err
		}
	}
	return count, nil
}

func VerifySourceCredentials(ctx context.Context, path, sourceSHA string, cipher *secrets.Cipher) (int, error) {
	source, err := openIdentitySnapshot(ctx, path, sourceSHA)
	if err != nil {
		return 0, err
	}
	defer source.Close()
	count, err := verifyIdentitySecrets(ctx, source.db, cipher, false)
	if err != nil {
		return count, err
	}
	return count, source.verify()
}
func (s *Store) VerifyCredentials(ctx context.Context, cipher *secrets.Cipher) (int, error) {
	count, err := verifyIdentitySecrets(ctx, s.db, cipher, true)
	if err != nil {
		return count, err
	}
	setupCount, err := s.verifySetupSecrets(ctx, cipher)
	return count + setupCount, err
}
func (s *Store) CheckImportDestination(ctx context.Context, sourceSHA string) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM identity_go_snapshot_imports WHERE source_sha256=?", sourceSHA).Scan(&count); err != nil {
		return false, err
	}
	if count == 1 {
		return true, nil
	}
	return false, emptyIdentityDestination(ctx, s.db)
}
