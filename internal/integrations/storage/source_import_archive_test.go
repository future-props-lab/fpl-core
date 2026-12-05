package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func sourceArchiveFixture(t *testing.T) (sourceReaderFixture, SourceMaintenanceArchive) {
	t.Helper()
	f := integrationsSourceFixture(t, func(db *sql.DB) {
		_, err := db.Exec(`CREATE TABLE typed_unknown(i,r,t,b,n,emptytext,emptyblob);INSERT INTO typed_unknown VALUES(9007199254740993,1.0,CAST(X'FF0041' AS TEXT),X'00FF0102',NULL,'',X'');CREATE TABLE future_without_rowid(id TEXT PRIMARY KEY NOT NULL,value BLOB) WITHOUT ROWID;INSERT INTO future_without_rowid VALUES('a',X'FF00');INSERT INTO future_unknown_global VALUES('private-meta',CAST('GLOBAL-PRIVATE-SOURCE-METADATA' AS BLOB));CREATE TABLE future_autoincrement(id INTEGER PRIMARY KEY AUTOINCREMENT,payload BLOB);INSERT INTO future_autoincrement VALUES(7,X'FF');INSERT INTO future_autoincrement VALUES(99,X'AA');DELETE FROM future_autoincrement WHERE id=99`)
		if err != nil {
			t.Fatal(err)
		}
	})
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	cipher, err := secrets.DecodeKey("HR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0=")
	if err != nil {
		t.Fatal(err)
	}
	return f, SourceMaintenanceArchive{Root: root, Cipher: cipher, CheckMaintenance: func(ctx context.Context, _ SourceMaintenanceScope) error { return ctx.Err() }}
}
func sourceArchiveRecords(t *testing.T, a SourceMaintenanceArchive, r SourceMaintenanceReceipt) []sourceArchiveRecord {
	t.Helper()
	f, err := os.Open(filepath.Join(a.Root, r.key, "facts.enc"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	reader, err := newSourceArchiveReader(context.Background(), f, a.Cipher)
	if err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(reader)
	var out []sourceArchiveRecord
	for {
		var record sourceArchiveRecord
		err = d.Decode(&record)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, record)
	}
	return out
}
func TestSourceIntegrationArchivePreservesAllSQLiteTypesOwnersUnknownAndSchema(t *testing.T) {
	f, a := sourceArchiveFixture(t)
	ctx := context.Background()
	receipt, err := a.Write(ctx, f.reader, f.request)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := receipt.Verify(ctx)
	if err != nil || summary.Tables != 26 {
		t.Fatal("archive closure", summary, err)
	}
	files := []string{"facts.enc", "intent.json", "receipt.json"}
	for _, name := range files {
		p := filepath.Join(a.Root, receipt.key, name)
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		info, _ := os.Stat(p)
		if info.Mode().Perm() != 0600 {
			t.Fatal("not private")
		}
		for _, text := range []string{"GLOBAL-PRIVATE-SOURCE-METADATA", "owner-a", "owner-b", "/INERT/UNTRUSTED/ABSOLUTE/", "native:tool"} {
			if bytes.Contains(data, []byte(text)) {
				t.Fatal("maintenance plaintext exposed", name)
			}
		}
	}
	records := sourceArchiveRecords(t, a, receipt)
	var typed *sourceArchiveRecord
	counts := map[string]int{}
	for i := range records {
		r := &records[i]
		if r.Kind == "row" {
			counts[string(r.Name)]++
		}
		if r.Kind == "row" && string(r.Name) == "typed_unknown" {
			typed = r
		}
	}
	if counts["integration_skills"] != 2 || counts["integration_skill_versions"] != 4 || counts["integration_native_mcp_observations"] != 1 || counts["integration_validation_attempts"] != 1 || counts["sqlite_schema"] == 0 || counts["future_without_rowid"] != 1 || counts["sqlite_sequence"] != 1 {
		t.Fatal("history/global owner facts omitted", counts)
	}
	if typed == nil || len(typed.Cells) != 7 || typed.Cells[0] != (sourceImportCell{"integer", "9007199254740993"}) || typed.Cells[1] != (sourceImportCell{"real", "3ff0000000000000"}) || typed.Cells[2] != (sourceImportCell{"text", base64.StdEncoding.EncodeToString([]byte{255, 0, 65})}) || typed.Cells[3] != (sourceImportCell{"blob", base64.StdEncoding.EncodeToString([]byte{0, 255, 1, 2})}) || typed.Cells[4] != (sourceImportCell{"null", ""}) || typed.Cells[5] != (sourceImportCell{"text", ""}) || typed.Cells[6] != (sourceImportCell{"blob", ""}) {
		t.Fatal("SQLite storage class/original bytes changed")
	}
	if _, err = json.Marshal(receipt); err == nil {
		t.Fatal("maintenance receipt serialized")
	}
	// Another owner's legitimate request reuses this physical all-owner archive;
	// neither their owner selection nor their account key is an archive namespace.
	other := f.request
	other.SourceOwner, other.TargetAccount = "owner-b", "target-b"
	again, err := a.Write(ctx, f.reader, other)
	if err != nil || again.sha != receipt.sha {
		t.Fatal("all-owner archive copied again", err)
	}
	entries, _ := os.ReadDir(a.Root)
	if len(entries) != 1 {
		t.Fatal("duplicate physical archive")
	}
	closed := a
	a = SourceMaintenanceArchive{}
	reopened, err := closed.Write(ctx, f.reader, f.request)
	if err != nil || reopened.sha != receipt.sha {
		t.Fatal("restart changed ciphertext", err)
	}
}

func TestSourceIntegrationArchiveSourceBindingCannotBeRewrittenInPlainReceipt(t *testing.T) {
	f, a := sourceArchiveFixture(t)
	ctx := context.Background()
	r, err := a.Write(ctx, f.reader, f.request)
	if err != nil {
		t.Fatal(err)
	}
	root, err := openSourceMaintenanceRoot(a.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	component, err := sourceMaintenanceChild(root, r.key)
	if err != nil {
		t.Fatal(err)
	}
	defer component.Close()
	raw, err := os.ReadFile(filepath.Join(a.Root, r.key, "receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest sourceMaintenanceManifest
	if json.Unmarshal(raw, &manifest) != nil {
		t.Fatal("receipt")
	}
	scope := r.scope
	scope.Source.DatabaseSHA256 = strings.Repeat("c", 64)
	manifest.Source = scope.Source
	raw, _ = jsonio.Bytes(manifest)
	os.WriteFile(filepath.Join(a.Root, r.key, "receipt.json"), raw, 0600)
	intent, _ := jsonio.Bytes(struct {
		Version   int
		Source    SourceMaintenanceEvidence
		KeyDomain string
	}{1, scope.Source, scope.KeyDomain})
	os.WriteFile(filepath.Join(a.Root, r.key, "intent.json"), intent, 0600)
	if _, _, err = readSourceMaintenanceArchive(ctx, component, a.Cipher, scope); err == nil {
		t.Fatal("plaintext metadata rebound authenticated facts to another source")
	}
}
func TestSourceIntegrationArchiveConcurrentOnceAndNoTargetTables(t *testing.T) {
	f, a := sourceArchiveFixture(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var sha string
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := a.Write(context.Background(), f.reader, f.request)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if sha == "" {
				sha = r.sha
			} else if sha != r.sha {
				t.Error("ciphertext was replaced")
			}
		}()
	}
	wg.Wait()
	entries, _ := os.ReadDir(a.Root)
	if len(entries) != 1 {
		t.Fatal("duplicate archive roots")
	}
	files, _ := os.ReadDir(filepath.Dir(f.request.Business.Database.Path))
	for _, entry := range files {
		if strings.Contains(entry.Name(), "-wal") || strings.Contains(entry.Name(), "-journal") {
			t.Fatal("source opened writable")
		}
	}
}
func TestSourceIntegrationArchiveRejectsMissingAuthorityWrongKeysLinksAndTampering(t *testing.T) {
	for _, mode := range []string{"same-personal-key", "no-maintenance", "unknown-component", "cancelled", "late-staging", "late-maintenance", "facts-tampered", "facts-link", "receipt-tampered", "intent-tampered", "key-changed", "source-drift"} {
		t.Run(mode, func(t *testing.T) {
			f, a := sourceArchiveFixture(t)
			ctx := context.Background()
			switch mode {
			case "same-personal-key":
				a.Cipher = f.targetCipher
			case "no-maintenance":
				a.CheckMaintenance = nil
			case "unknown-component":
				b, _ := f.reader.sourceBinding(ctx, f.request)
				scope, _ := a.scope(SourceMaintenanceEvidence{b.SourceRevision, b.ManifestSHA256, b.DatabaseSHA256, f.request.Business.Database.Bytes})
				os.Mkdir(filepath.Join(a.Root, sourceMaintenanceKey(scope.Source)), 0700)
			case "cancelled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "late-staging":
				n := 0
				prior := f.reader.CheckStaging
				f.reader.CheckStaging = func(ctx context.Context, b SourceImportBinding) error {
					n++
					if n == 3 {
						return errors.New("synthetic staging revoked")
					}
					return prior(ctx, b)
				}
			case "late-maintenance":
				n := 0
				a.CheckMaintenance = func(context.Context, SourceMaintenanceScope) error {
					n++
					if n == 2 {
						return errors.New("synthetic maintenance revoked")
					}
					return nil
				}
			}
			r, err := a.Write(ctx, f.reader, f.request)
			if mode == "same-personal-key" || mode == "no-maintenance" || mode == "unknown-component" || mode == "cancelled" || mode == "late-staging" || mode == "late-maintenance" {
				if err == nil {
					t.Fatal("unconfirmed archive accepted")
				}
				if mode == "late-staging" || mode == "late-maintenance" {
					a.CheckMaintenance = func(context.Context, SourceMaintenanceScope) error { return nil }
					f.reader.CheckStaging = func(context.Context, SourceImportBinding) error { return nil }
					if _, e := a.Write(context.Background(), f.reader, f.request); e == nil {
						t.Fatal("incomplete archive was adopted")
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "facts-tampered":
				file, _ := os.OpenFile(filepath.Join(a.Root, r.key, "facts.enc"), os.O_WRONLY, 0)
				file.WriteAt([]byte("x"), 100)
				file.Close()
			case "facts-link":
				p := filepath.Join(a.Root, r.key, "facts.enc")
				os.Remove(p)
				os.Symlink(f.request.Business.Database.Path, p)
			case "receipt-tampered":
				os.WriteFile(filepath.Join(a.Root, r.key, "receipt.json"), []byte(`{}`), 0600)
			case "intent-tampered":
				os.WriteFile(filepath.Join(a.Root, r.key, "intent.json"), []byte(`{}`), 0600)
			case "key-changed":
				r.archive.Cipher = f.sourceCipher
			case "source-drift":
				file, _ := os.OpenFile(f.request.Business.Database.Path, os.O_WRONLY, 0)
				file.WriteAt([]byte("x"), 500)
				file.Close()
				if _, err = a.Write(ctx, f.reader, f.request); err == nil {
					t.Fatal("new request accepted changed source")
				}
				if _, err = r.Verify(ctx); err != nil {
					t.Fatal("confirmed retained original archive lost", err)
				}
				return
			}
			if _, err = r.Verify(ctx); err == nil {
				t.Fatal("changed archive accepted")
			}
		})
	}
}
func TestSourceIntegrationArchiveFailedReceiptPublishRetainsFactsWithoutOverwrite(t *testing.T) {
	f, a := sourceArchiveFixture(t)
	n := 0
	a.CheckMaintenance = func(ctx context.Context, s SourceMaintenanceScope) error {
		n++
		if n == 2 {
			return os.WriteFile(filepath.Join(a.Root, sourceMaintenanceKey(s.Source), "receipt.json"), []byte("unknown-existing"), 0600)
		}
		return ctx.Err()
	}
	if _, err := a.Write(context.Background(), f.reader, f.request); err == nil {
		t.Fatal("receipt collision accepted")
	}
	entries, _ := os.ReadDir(a.Root)
	if len(entries) != 1 {
		t.Fatal("missing retained component")
	}
	p := filepath.Join(a.Root, entries[0].Name(), "facts.enc")
	before, err := os.ReadFile(p)
	if err != nil || len(before) < 100 {
		t.Fatal("confirmed source bytes not retained", err)
	}
	a.CheckMaintenance = func(context.Context, SourceMaintenanceScope) error { return nil }
	if _, err = a.Write(context.Background(), f.reader, f.request); err == nil {
		t.Fatal("unknown existing receipt adopted")
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("retry overwrote evidence")
	}
}

func TestSourceIntegrationArchiveAuthenticatedSealRejectsRepeatedValidCipherChunks(t *testing.T) {
	_, a := sourceArchiveFixture(t)
	scope := SourceMaintenanceScope{Source: SourceMaintenanceEvidence{SourceIntegrationsRevision, strings.Repeat("a", 64), strings.Repeat("b", 64), 1234}}
	scope.KeyDomain, _ = a.Cipher.SourceImportDomain()
	var output bytes.Buffer
	w, err := newSourceArchiveWriter(&output, a.Cipher, scope)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, rec := range []sourceArchiveRecord{{Kind: "binding", Source: &scope.Source, KeyDomain: scope.KeyDomain}, {Kind: "table", Name: []byte("synthetic"), Columns: [][]byte{[]byte("value")}, Rows: 1}, {Kind: "row", Name: []byte("synthetic"), Cells: []sourceImportCell{{"blob", base64.StdEncoding.EncodeToString(append(bytes.Repeat([]byte{65}, 120000), bytes.Repeat([]byte{66}, 120000)...))}}}} {
		if err = enc.Encode(rec); err != nil {
			t.Fatal(err)
		}
	}
	w.tables[base64.StdEncoding.EncodeToString([]byte("synthetic"))] = 1
	if err = w.seal(); err != nil {
		t.Fatal(err)
	}
	if err = w.finish(); err != nil {
		t.Fatal(err)
	}
	m := sourceMaintenanceManifest{1, scope.Source, scope.KeyDomain, w.cipherSHA(), w.plainSHA(), w.bytes, w.frames, w.tables}
	if err = verifySourceTypedArchive(context.Background(), bytes.NewReader(output.Bytes()), a.Cipher, m); err != nil {
		t.Fatal("baseline", err)
	}
	// A filesystem writer can copy an authentic middle Fernet token and rewrite
	// its unauthenticated sequence/header and receipt hashes, but cannot replace
	// the authenticated completion seal's original prefix digest.
	raw := append([]byte(nil), output.Bytes()...)
	var starts []int
	for offset := len(sourceArchiveMagic); offset < len(raw); {
		starts = append(starts, offset)
		offset += 12 + int(binary.LittleEndian.Uint32(raw[offset:offset+4]))
	}
	if len(starts) < 4 {
		t.Fatal("fixture has too few frames")
	}
	n1 := int(binary.LittleEndian.Uint32(raw[starts[1] : starts[1]+4]))
	n2 := int(binary.LittleEndian.Uint32(raw[starts[2] : starts[2]+4]))
	if n1 != n2 {
		t.Fatal("middle frame sizes")
	}
	copy(raw[starts[2]+12:starts[2]+12+n2], raw[starts[1]+12:starts[1]+12+n1])
	reader, err := newSourceArchiveReader(context.Background(), bytes.NewReader(raw), a.Cipher)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(io.Discard, reader); err != nil {
		t.Fatal("valid frame tokens rejected before seal", err)
	}
	m.CipherSHA256 = sourceImportHash(raw)
	m.PlainSHA256 = fmt.Sprintf("%x", reader.plain.Sum(nil))
	if err = verifySourceTypedArchive(context.Background(), bytes.NewReader(raw), a.Cipher, m); err == nil {
		t.Fatal("repeated authenticated chunks forged full-source completion")
	}
}
