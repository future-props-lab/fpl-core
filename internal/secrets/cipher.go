// Package secrets preserves Core-owned Fernet credentials and private access records.
package secrets

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fernet/fernet-go"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type Cipher struct{ key *fernet.Key }

func DecodeKey(key string) (*Cipher, error) {
	k, err := fernet.DecodeKey(strings.TrimSpace(key))
	if err != nil {
		return nil, fmt.Errorf("原加密密钥无效")
	}
	return &Cipher{key: k}, nil
}
func Load(root string) (*Cipher, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	data, err := privatefile.Read(filepath.Join(root, "secret.key"), 128)
	if err != nil {
		return nil, fmt.Errorf("原加密密钥不可用；未生成替代密钥")
	}
	return DecodeKey(string(data))
}
func Initialize(root string) (*Cipher, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	k := new(fernet.Key)
	if err := k.Generate(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(root, "secret.key"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.WriteString(k.Encode()); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	directory, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	err = directory.Sync()
	directory.Close()
	if err != nil {
		return nil, err
	}
	return &Cipher{key: k}, nil
}
func (c *Cipher) Encrypt(plain string) (string, error) {
	if len(plain) > 16<<20 {
		return "", fault.New(422, "invalid_request", "加密记录超过大小限制")
	}
	v, err := fernet.EncryptAndSign([]byte(plain), c.key)
	if err != nil {
		return "", fmt.Errorf("记录加密失败")
	}
	return string(v), nil
}
func (c *Cipher) Decrypt(encoded string) (string, error) {
	return c.DecryptTTL(encoded, 0)
}

func (c *Cipher) DecryptTTL(encoded string, ttl time.Duration) (string, error) {
	if len(encoded) > 32<<20 {
		return "", fault.New(422, "credential_unreadable", "加密记录超过大小限制")
	}
	v := fernet.VerifyAndDecrypt([]byte(encoded), ttl, []*fernet.Key{c.key})
	if v == nil || !utf8.Valid(v) {
		return "", fault.New(422, "credential_unreadable", "凭据无法解密，请检查服务的原始密钥")
	}
	return string(v), nil
}
func (c *Cipher) ReadJSON(path string, value any) error {
	data, err := privatefile.Read(path, 32<<20)
	if err != nil {
		return err
	}
	plain, err := c.Decrypt(string(data))
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(plain), value)
}
func (c *Cipher) WriteJSON(path string, value any) error {
	plain, err := json.Marshal(value)
	if err != nil {
		return err
	}
	encoded, err := c.Encrypt(string(plain))
	if err != nil {
		return err
	}
	return privatefile.Write(path, []byte(encoded))
}
