// Package sourceimport contains explicit, offline source import capabilities.
package sourceimport

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/pelletier/go-toml/v2"
)

const CredentialsSourceRevision = "ef9839797833729c62b7e01eadba1ae323ec03dd"
const credentialsConfigPath = "backend/config.toml"

// CredentialsFileEvidence must come from the approved freeze evidence. The
// reader verifies actual bytes rather than trusting these declarations alone.
type CredentialsFileEvidence struct {
	Path   string
	Bytes  int64
	SHA256 string
}
type CredentialsRequest struct {
	SnapshotRoot     string
	Manifest, Config CredentialsFileEvidence
	SourceRevision   string
}
type CredentialsFingerprint struct {
	SourceRevision string `json:"source_revision"`
	ManifestSHA256 string `json:"manifest_sha256"`
	ConfigSHA256   string `json:"config_sha256"`
	ConfigBytes    int64  `json:"config_bytes"`
}

// Credentials exposes only decryption and an explicitly requested private key
// file. Its value/pointer formatting and serialization never reveal source data.
// Close revokes all copies of this capability and clears its owned byte buffer;
// Go/parser/cipher internal allocations are not guaranteed to be zeroized.
type Credentials struct{ state *credentialsState }
type credentialsState struct {
	mu          sync.RWMutex
	cipher      *secrets.Cipher
	key         []byte
	fingerprint CredentialsFingerprint
}

func (Credentials) String() string   { return "private source credential capability" }
func (Credentials) GoString() string { return "private source credential capability" }
func (Credentials) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private source credential capability")
}
func (Credentials) MarshalJSON() ([]byte, error) { return nil, credentialsError() }
func (Credentials) MarshalText() ([]byte, error) { return nil, credentialsError() }
func credentialsError() error {
	return fmt.Errorf("来源凭据文件或配置核验失败；未生成替代密钥")
}
func (c *Credentials) Fingerprint() CredentialsFingerprint {
	if c == nil || c.state == nil {
		return CredentialsFingerprint{}
	}
	c.state.mu.RLock()
	defer c.state.mu.RUnlock()
	return c.state.fingerprint
}
func (c *Credentials) Decrypt(encoded string) (string, error) {
	if c == nil || c.state == nil {
		return "", credentialsError()
	}
	c.state.mu.RLock()
	defer c.state.mu.RUnlock()
	if c.state.cipher == nil {
		return "", credentialsError()
	}
	plain, err := c.state.cipher.Decrypt(encoded)
	if err != nil {
		return "", credentialsError()
	}
	return plain, nil
}
func (c *Credentials) Close() error {
	if c == nil || c.state == nil {
		return nil
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	clear(c.state.key)
	c.state.key = nil
	c.state.cipher = nil
	return nil
}

// ReadCredentials never executes source configuration code or consults the
// environment. It verifies held descriptors for manifest and config, parses the
// original [security].secrets_key field, and constructs the existing Go Cipher
// in memory. It does not decrypt any source ciphertext or write a target.
func ReadCredentials(ctx context.Context, r CredentialsRequest) (out *Credentials, resultErr error) {
	defer func() {
		if ctx.Err() != nil {
			if out != nil {
				out.Close()
			}
			out = nil
			resultErr = ctx.Err()
		}
	}()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if r.SourceRevision != CredentialsSourceRevision {
		return nil, credentialsError()
	}
	root, err := filepath.Abs(r.SnapshotRoot)
	if err != nil {
		return nil, credentialsError()
	}
	path, err := filepath.Abs(r.Config.Path)
	if err != nil || path != filepath.Join(root, credentialsConfigPath) {
		return nil, credentialsError()
	}
	manifest, err := credentialsOpen(r.Manifest, 64<<20)
	if err != nil {
		return nil, err
	}
	defer manifest.file.Close()
	manifestRaw, err := manifest.read(ctx, r.Manifest)
	if err != nil {
		return nil, err
	}
	defer clear(manifestRaw)
	if err := credentialsManifest(manifestRaw, r.Config); err != nil {
		return nil, err
	}
	config, err := credentialsOpen(r.Config, 4<<20)
	if err != nil {
		return nil, err
	}
	defer config.file.Close()
	if config.version.Mode&0077 != 0 {
		return nil, credentialsError()
	}
	raw, err := config.read(ctx, r.Config)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	key, err := credentialsParse(raw)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	cipher, err := secrets.DecodeKey(string(key))
	if err != nil {
		return nil, credentialsError()
	}
	if manifest.verify() != nil || config.verify() != nil {
		return nil, credentialsError()
	}
	return &Credentials{state: &credentialsState{cipher: cipher, key: append([]byte(nil), key...), fingerprint: CredentialsFingerprint{r.SourceRevision, r.Manifest.SHA256, r.Config.SHA256, r.Config.Bytes}}}, nil
}
func credentialsParse(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 4<<20 || !utf8.Valid(raw) {
		return nil, credentialsError()
	}
	var document map[string]any
	// Parse the entire document: syntax/duplicate-key errors in any section are
	// fatal. Never return TOML errors, since they may contain whole source lines.
	if toml.Unmarshal(raw, &document) != nil {
		return nil, credentialsError()
	}
	for section, value := range document {
		allowed, ok := credentialsFields[section]
		entries, table := value.(map[string]any)
		if !ok || !table {
			return nil, credentialsError()
		}
		for field, value := range entries {
			kind, ok := allowed[field]
			if !ok {
				return nil, credentialsError()
			}
			valid := false
			switch kind {
			case "string":
				_, valid = value.(string)
			case "bool":
				_, valid = value.(bool)
			case "integer":
				_, valid = value.(int64)
			case "table":
				_, valid = value.(map[string]any)
			case "strings":
				items, ok := value.([]any)
				valid = ok
				separator := ":"
				if field == "cors_origins" || field == "apps_turn_urls" {
					separator = ","
				}
				for _, item := range items {
					s, ok := item.(string)
					if !ok || strings.Contains(s, separator) {
						valid = false
					}
				}
			}
			if !valid {
				return nil, credentialsError()
			}
		}
	}
	security, ok := document["security"].(map[string]any)
	if !ok {
		return nil, credentialsError()
	}
	value, ok := security["secrets_key"].(string)
	if !ok {
		return nil, credentialsError()
	}
	// Reject Go's extra hexadecimal-key spelling: the original Python Fernet
	// expected base64, and a syntactically different input must not change keys.
	decoded, err := base64.URLEncoding.Strict().DecodeString(value)
	defer clear(decoded)
	if err != nil || len(decoded) != 32 || base64.URLEncoding.EncodeToString(decoded) != value {
		return nil, credentialsError()
	}
	return []byte(value), nil
}
