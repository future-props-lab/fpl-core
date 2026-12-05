package sourceimport

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
)

func settingsFullFixture(t *testing.T) CredentialsRequest {
	t.Helper()
	var text strings.Builder
	names := make([]string, 0, len(credentialsFields))
	for name := range credentialsFields {
		names = append(names, name)
	}
	for _, section := range names {
		text.WriteString("[" + section + "]\n")
		for name, kind := range credentialsFields[section] {
			switch kind {
			case "bool":
				text.WriteString(name + " = false\n")
			case "integer":
				text.WriteString(name + " = 9007199254740993\n")
			case "strings":
				text.WriteString(name + " = ['inert-value']\n")
			case "table":
				text.WriteString(name + " = { nested = 'OLD-SERVICE-SECRET' }\n")
			case "string":
				value := "/inert/old-machine-path"
				if section == "integrations" && name == "temp_media_upload_url" {
					value = "https://generic.invalid/upload?token=keep%2F&empty="
				}
				if section == "integrations" && name == "autodl_temp_media_upload_url" {
					value = ""
				}
				text.WriteString(name + " = '" + value + "'\n")
			}
		}
	}
	text.WriteString("[future_unknown]\nflag = true\ncount = 9007199254740993\nfloat = nan\ndate = 2026-12-05\nclock = 12:34:56.123\nwhen = 2026-12-05T12:34:56+08:00\nsecret = 'OLD-UNKNOWN-SECRET'\n")
	return credentialsFixture(t, text.String())
}
func settingsMaintenanceFixture(t *testing.T) (SettingsArchive, *secrets.Cipher) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	cipher, err := secrets.DecodeKey(base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{29}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return SettingsArchive{Root: root, MaintenanceCipher: cipher, CheckMaintenance: func(ctx context.Context, _ SettingsArchiveScope) error { return ctx.Err() }}, cipher
}
func TestSourceSettingsReadAndMaintenanceArchivePreserveAllTypedFieldsOnce(t *testing.T) {
	r := settingsFullFixture(t)
	ctx := context.Background()
	snapshot, err := ReadSettings(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if s := snapshot.Summary(); s.Sections != len(credentialsFields)+1 || s.UnknownSections != 1 {
		t.Fatal("sections silently discarded")
	}
	urls, err := snapshot.PublicValues()
	if err != nil || len(urls) != 2 || string(urls["autodl_temporary_upload_url"]) != `""` || !bytes.Contains(urls["temporary_upload_url"], []byte("keep%2F")) {
		t.Fatal("URL presence/parameters lost", err)
	}
	archive, _ := settingsMaintenanceFixture(t)
	var wg sync.WaitGroup
	receipts := make(chan SettingsArchiveReceipt, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := archive.Write(ctx, snapshot)
			if e != nil {
				t.Error("maintenance archive failed", e)
			} else {
				receipts <- r
			}
		}()
	}
	wg.Wait()
	close(receipts)
	var first SettingsArchiveReceipt
	count := 0
	for r := range receipts {
		count++
		if first.sha == "" {
			first = r
		} else if first.sha != r.sha {
			t.Fatal("multiple ciphertext artifacts")
		}
	}
	if count != 8 {
		t.Fatal("missing receipts")
	}
	path := filepath.Join(archive.Root, settingsArchiveDirectory, "frozen", "archive.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("OLD-UNKNOWN-SECRET")) || bytes.Contains(raw, []byte("OLD-SERVICE-SECRET")) || bytes.Contains(raw, []byte("inert/old-machine")) {
		t.Fatal("plaintext machine config written")
	}
	plain, hash, found, err := archive.read(ctx, first.scope)
	if err != nil || !found || hash != first.sha {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(r.Config.Path)
	if !bytes.Equal(plain.Raw, original) || !bytes.Contains(plain.Typed, []byte("9007199254740993")) || !bytes.Contains(plain.Typed, []byte(`"float64-bits"`)) {
		t.Fatal("typed/raw values changed")
	}
	clear(plain.Raw)
	clear(plain.Typed)
	if err = first.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = json.Marshal(first); err == nil {
		t.Fatal("opaque receipt serialized")
	}
	if _, err = json.Marshal(snapshot); err == nil {
		t.Fatal("source settings serialized")
	}
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = snapshot.PublicValues(); err == nil {
		t.Fatal("closed source capability read")
	}
}
func TestSourceSettingsArchiveRejectsDriftUnknownRootsAndBadKnownProjection(t *testing.T) {
	for _, mode := range []string{"source-drift", "unknown-fields", "wrong-known-type", "existing-empty", "cipher-change", "archive-link", "tamper"} {
		t.Run(mode, func(t *testing.T) {
			config := "[integrations]\ntemp_media_upload_url='https://generic.invalid/x?a=1&b=%2F'\n[unknown]\npath='/old/runner'\n"
			if mode == "wrong-known-type" {
				config = "[integrations]\ntemp_media_upload_url=false\n"
			}
			r := credentialsFixture(t, config)
			if mode == "source-drift" {
				os.WriteFile(r.Config.Path, []byte(config+"#changed"), 0600)
				if _, err := ReadSettings(context.Background(), r); err == nil {
					t.Fatal("source drift accepted")
				}
				return
			}
			snapshot, err := ReadSettings(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			defer snapshot.Close()
			a, _ := settingsMaintenanceFixture(t)
			if mode == "existing-empty" {
				os.Mkdir(filepath.Join(a.Root, settingsArchiveDirectory), 0700)
				if _, err = a.Write(context.Background(), snapshot); err == nil {
					t.Fatal("unknown directory adopted")
				}
				return
			}
			receipt, err := a.Write(context.Background(), snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "wrong-known-type" {
				if _, err = snapshot.PublicValues(); err == nil {
					t.Fatal("bad known type coerced")
				}
				return
			}
			if mode == "unknown-fields" {
				return
			}
			path := filepath.Join(a.Root, settingsArchiveDirectory, "frozen", "archive.json")
			switch mode {
			case "cipher-change":
				other, _ := secrets.DecodeKey(syntheticOtherKey)
				receipt.archive.MaintenanceCipher = other
			case "archive-link":
				os.Remove(path)
				os.Symlink(r.Config.Path, path)
			case "tamper":
				os.WriteFile(path, []byte(`{}`), 0600)
			}
			if err = receipt.Verify(context.Background()); err == nil {
				t.Fatal("changed archive accepted")
			}
		})
	}
}
