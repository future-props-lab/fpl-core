package secrets

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPythonFernetAndTamperRejection(t *testing.T) {
	data, err := os.ReadFile("testdata/python-fernet.json")
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	c, err := DecodeKey(v["key"].(string))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := c.Decrypt(v["ciphertext"].(string))
	if err != nil || plain != v["plain"] {
		t.Fatal("Python ciphertext could not be read", err)
	}
	encoded, err := c.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Decrypt(encoded); err != nil || got != plain {
		t.Fatal("roundtrip failed", err)
	}
	modified := []byte(encoded)
	modified[len(modified)/2] ^= 1
	if _, err := c.Decrypt(string(modified)); err == nil {
		t.Fatal("modified ciphertext accepted")
	}
}
func TestMissingKeyNeverReplaced(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	if _, err := Load(root); err == nil {
		t.Fatal("missing key accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "secret.key")); !os.IsNotExist(err) {
		t.Fatal("replacement key generated")
	}
	first, err := Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	v, err := first.Encrypt("synthetic-only")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Initialize(root); err == nil {
		t.Fatal("original key overwritten")
	}
	loaded, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := loaded.Decrypt(v); err != nil || got != "synthetic-only" {
		t.Fatal("original key not preserved", err)
	}
}
