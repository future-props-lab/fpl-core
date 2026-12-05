package secrets

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// SourceImportDomain identifies one target encryption domain without exposing
// its key. Only private migration intents/receipts should retain this value;
// it is not an account identity, execution authority or public diagnostic.
func (c *Cipher) SourceImportDomain() (string, error) {
	if c == nil || c.key == nil {
		return "", fmt.Errorf("目标迁入密钥域不可用")
	}
	valid := false
	for _, b := range c.key {
		valid = valid || b != 0
	}
	if !valid {
		return "", fmt.Errorf("目标迁入密钥域不可用")
	}
	h := hmac.New(sha256.New, c.key[:])
	h.Write([]byte("fpl-source-catalog-target-key-domain-v1"))
	return hex.EncodeToString(h.Sum(nil)), nil
}
