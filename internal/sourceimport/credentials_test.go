package sourceimport

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
)

const syntheticSourceKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
const syntheticOtherKey = "Hx4dHBsaGRgXFhUUExIREA8ODQwLCgkIBwYFBAMCAQA="

func credentialsFixture(t *testing.T, config string) CredentialsRequest {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := CredentialsRequest{SnapshotRoot: root, SourceRevision: CredentialsSourceRevision, Manifest: CredentialsFileEvidence{Path: filepath.Join(root, "manifest.json")}, Config: CredentialsFileEvidence{Path: filepath.Join(root, credentialsConfigPath)}}
	if os.Mkdir(filepath.Dir(r.Config.Path), 0700) != nil {
		t.Fatal("fixture directory")
	}
	if os.WriteFile(r.Config.Path, []byte(config), 0600) != nil {
		t.Fatal("fixture config")
	}
	r.Config.Bytes = int64(len(config))
	r.Config.SHA256 = credentialsSHA([]byte(config))
	raw, err := json.Marshal(map[string]any{"files": map[string]any{credentialsConfigPath: credentialsManifestEntry{r.Config.Bytes, r.Config.SHA256, 0600}}, "symlinks": map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if os.WriteFile(r.Manifest.Path, raw, 0600) != nil {
		t.Fatal("fixture manifest")
	}
	r.Manifest.Bytes = int64(len(raw))
	r.Manifest.SHA256 = credentialsSHA(raw)
	return r
}
func validCredentialsTOML() string { return "[security]\nsecrets_key = '" + syntheticSourceKey + "'\n" }
func mustCredentials(t *testing.T) *Credentials {
	t.Helper()
	r := credentialsFixture(t, validCredentialsTOML())
	c, err := ReadCredentials(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func TestCredentialsReadCapabilityNoExportAndRevocation(t *testing.T) {
	r := credentialsFixture(t, validCredentialsTOML())
	c, err := ReadCredentials(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if f := c.Fingerprint(); f.ConfigSHA256 != r.Config.SHA256 || f.ManifestSHA256 != r.Manifest.SHA256 || f.ConfigBytes != r.Config.Bytes {
		t.Fatal("fingerprint not bound")
	}
	source, err := secrets.DecodeKey(syntheticSourceKey)
	if err != nil {
		t.Fatal(err)
	}
	token, err := source.Encrypt("合成凭据")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := c.Decrypt(token)
	if err != nil || plain != "合成凭据" {
		t.Fatal("original source key not preserved")
	}
	other, _ := secrets.DecodeKey(syntheticOtherKey)
	bad, _ := other.Encrypt("合成凭据")
	if _, err := c.Decrypt(bad); err == nil {
		t.Fatal("wrong key accepted")
	}
	entries, _ := os.ReadDir(r.SnapshotRoot)
	if len(entries) != 2 {
		t.Fatal("read exported additional files")
	}
	for _, value := range []any{c, *c} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
			s := fmt.Sprintf(format, value)
			if strings.Contains(s, syntheticSourceKey) || strings.Contains(s, "AAECAw") {
				t.Fatal("format leaked")
			}
		}
		if _, err := json.Marshal(value); err == nil {
			t.Fatal("credential serialized")
		}
	}
	copy := *c
	c.Close()
	if _, err := copy.Decrypt(token); err == nil {
		t.Fatal("copy bypassed close")
	}
	if _, err := c.WritePrivateKey(filepath.Join(r.SnapshotRoot, "after-close")); err == nil {
		t.Fatal("closed export accepted")
	}
}
func TestCredentialsRejectSourceEvidenceAndFileChanges(t *testing.T) {
	cases := map[string]func(*testing.T, *CredentialsRequest){
		"wrong-config-sha":   func(t *testing.T, r *CredentialsRequest) { r.Config.SHA256 = strings.Repeat("0", 64) },
		"wrong-manifest-sha": func(t *testing.T, r *CredentialsRequest) { r.Manifest.SHA256 = strings.Repeat("0", 64) },
		"wrong-size":         func(t *testing.T, r *CredentialsRequest) { r.Config.Bytes++ },
		"wrong-revision":     func(t *testing.T, r *CredentialsRequest) { r.SourceRevision = "unknown" },
		"wrong-path":         func(t *testing.T, r *CredentialsRequest) { r.Config.Path = r.Manifest.Path },
		"public-config":      func(t *testing.T, r *CredentialsRequest) { os.Chmod(r.Config.Path, 0644) },
		"symlink-config": func(t *testing.T, r *CredentialsRequest) {
			os.Rename(r.Config.Path, r.Config.Path+".original")
			os.Symlink(r.Config.Path+".original", r.Config.Path)
		},
		"symlink-parent": func(t *testing.T, r *CredentialsRequest) {
			dir := filepath.Dir(r.Config.Path)
			os.Rename(dir, dir+".original")
			os.Symlink(dir+".original", dir)
		},
		"manifest-mismatch": func(t *testing.T, r *CredentialsRequest) {
			raw := []byte(`{"files":{"backend/config.toml":{"bytes":1,"sha256":"` + r.Config.SHA256 + `","mode":384}},"symlinks":{}}`)
			os.WriteFile(r.Manifest.Path, raw, 0600)
			r.Manifest.Bytes = int64(len(raw))
			r.Manifest.SHA256 = credentialsSHA(raw)
		},
		"duplicate-manifest": func(t *testing.T, r *CredentialsRequest) {
			raw, _ := os.ReadFile(r.Manifest.Path)
			raw = append([]byte(`{"files":{},`), raw[1:]...)
			os.WriteFile(r.Manifest.Path, raw, 0600)
			r.Manifest.Bytes = int64(len(raw))
			r.Manifest.SHA256 = credentialsSHA(raw)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := credentialsFixture(t, validCredentialsTOML())
			mutate(t, &r)
			c, err := ReadCredentials(context.Background(), r)
			if c != nil || err == nil {
				t.Fatal("invalid source accepted")
			}
			if strings.Contains(err.Error(), syntheticSourceKey) {
				t.Fatal("error leaked")
			}
		})
	}
	for _, replace := range []bool{false, true} {
		r := credentialsFixture(t, validCredentialsTOML())
		held, err := credentialsOpen(r.Config, 4<<20)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(r.Config.Path)
		if replace {
			os.Rename(r.Config.Path, r.Config.Path+".old")
		}
		os.WriteFile(r.Config.Path, raw, 0600)
		if held.verify() == nil {
			t.Fatal("source mutation accepted")
		}
		held.file.Close()
	}
}
func TestCredentialsRejectTOMLSemanticsAndBadKeys(t *testing.T) {
	inputs := []string{"", "fpl_secrets_key = '" + syntheticSourceKey + "'", "[security]", "[security]\nsecrets_key=1", "[security]\nsecrets_key=true", "[security]\nsecrets_key=['" + syntheticSourceKey + "']", "[security]\nsecrets_key='bad-secret-canary'", "[security]\nsecrets_key='" + strings.Repeat("0", 64) + "'", "[security]\nsecrets_key=' " + syntheticSourceKey + "'", validCredentialsTOML() + "secrets_key='" + syntheticOtherKey + "'", validCredentialsTOML() + "secrets_key = 'syntax-secret-canary", validCredentialsTOML() + "unknown='bad-secret-canary'", validCredentialsTOML() + "[unknown]\nvalue='bad-secret-canary'", validCredentialsTOML() + "[website]\nport=true", validCredentialsTOML() + "[website]\nport=9000.0", validCredentialsTOML() + "[website]\npublic_enabled='true'", validCredentialsTOML() + "[http]\ncors_origins=[1]", validCredentialsTOML() + "[http]\ncors_origins=['a,b']", validCredentialsTOML() + "[deployment]\nenvironment='bad'"}
	for i, input := range inputs {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			r := credentialsFixture(t, input)
			c, err := ReadCredentials(context.Background(), r)
			if err == nil || c != nil {
				t.Fatal("invalid config accepted")
			}
			for _, secret := range []string{syntheticSourceKey, syntheticOtherKey, "secret-canary"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatal("error includes source content")
				}
			}
		})
	}
}
func TestCredentialsPrivateKeyExplicitExportAndCleanup(t *testing.T) {
	c := mustCredentials(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "key")
	f, err := c.WritePrivateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, _ := os.Stat(path)
	if stat.Mode().Perm() != 0600 {
		t.Fatal("key file permissions")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != syntheticSourceKey {
		t.Fatal("source key changed")
	}
	if _, err := c.WritePrivateKey(path); err == nil {
		t.Fatal("overwrote existing key")
	}
	for _, value := range []any{f, *f} {
		if _, err := json.Marshal(value); err == nil {
			t.Fatal("export serialized")
		}
		if strings.Contains(fmt.Sprintf("%#v", value), syntheticSourceKey) {
			t.Fatal("export formatted key")
		}
	}
	if f.Close() != nil || f.Close() != nil {
		t.Fatal("cleanup failed")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("key export remains")
	}
	for _, mode := range []string{"replace", "modify", "symlink"} {
		path := filepath.Join(root, mode)
		f, err := c.WritePrivateKey(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "modify" {
			os.WriteFile(path, []byte("unrelated"), 0600)
		} else {
			os.Rename(path, path+".owned")
			if mode == "symlink" {
				os.Symlink(path+".owned", path)
			} else {
				os.WriteFile(path, []byte("unrelated"), 0600)
			}
		}
		if f.Close() == nil {
			t.Fatal("changed exported key not detected")
		}
		if _, err := os.Lstat(path); err != nil {
			t.Fatal("removed unknown replacement")
		}
	}
	public := filepath.Join(root, "public")
	if err := os.Mkdir(public, 0700); err != nil {
		t.Fatal(err)
	}
	// Mkdir applies the caller's umask. Exercise a public destination even
	// when the test process runs with a private default (for example 077).
	if err := os.Chmod(public, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WritePrivateKey(filepath.Join(public, "key")); err == nil {
		t.Fatal("public destination allowed")
	}
}
func TestCredentialsCancellationAndConcurrentClose(t *testing.T) {
	r := credentialsFixture(t, validCredentialsTOML())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadCredentials(ctx, r); err != context.Canceled {
		t.Fatal(err)
	}
	h, err := credentialsOpen(r.Config, 4<<20)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := h.read(ctx, r.Config); err != context.Canceled || raw != nil {
		t.Fatal("cancelled copy retained data")
	}
	h.file.Close()
	c := mustCredentials(t)
	source, _ := secrets.DecodeKey(syntheticSourceKey)
	token, _ := source.Encrypt("test")
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Fingerprint()
			c.Decrypt(token)
			c.Close()
			if fmt.Sprintf("%#v", c) != "private source credential capability" {
				t.Error("source credential display lost its redaction")
			}
		}()
	}
	wg.Wait()
}
