package identity

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/future-props-lab/fpl-core/internal/secrets"
)

// verifySetupSecrets checks newly owned encrypted cells on ordinary startup,
// before a wrong or replaced key could be mistaken for absent installation data.
func (s *Store) verifySetupSecrets(ctx context.Context, cipher *secrets.Cipher) (int, error) {
	count := 0
	rows, err := s.db.QueryContext(ctx, "SELECT digest,cipher FROM identity_go_setup_app_secrets")
	if err != nil {
		return count, err
	}
	for rows.Next() {
		var hash, sealed string
		if err = rows.Scan(&hash, &sealed); err != nil {
			rows.Close()
			return count, err
		}
		count++
		if cipher == nil {
			rows.Close()
			return count, fmt.Errorf("安装凭据需要原始加密密钥")
		}
		plain, err := cipher.Decrypt(sealed)
		if err != nil || digest(plain) != hash {
			rows.Close()
			return count, fmt.Errorf("原安装凭据无法核对，没有替换密钥或配对")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return count, err
	}
	rows, err = s.db.QueryContext(ctx, "SELECT id,challenge,account_id,result_cipher FROM identity_go_setup_requests WHERE result_cipher IS NOT NULL")
	if err != nil {
		return count, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, challenge, account, sealed string
		if err = rows.Scan(&id, &challenge, &account, &sealed); err != nil {
			return count, err
		}
		count++
		if cipher == nil {
			return count, fmt.Errorf("安装回执需要原始加密密钥")
		}
		plain, err := cipher.Decrypt(sealed)
		var v setupEnvelope
		if err != nil || json.Unmarshal([]byte(plain), &v) != nil || v.RequestID != id || v.Challenge != challenge || v.Result.AccountID != account {
			return count, fmt.Errorf("原安装回执无法核对，没有清空授权")
		}
	}
	return count, rows.Err()
}
