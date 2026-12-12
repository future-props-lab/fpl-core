package sourcebusiness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func auditPath(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "private")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "request.json")
}

func writeAudit(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func rejectAudit(t *testing.T, path, revision string) {
	t.Helper()
	got, err := ReadAuditRequest(path, revision)
	if err != ErrUnverified || got != (AuditRequest{}) {
		t.Fatalf("expected an empty request and ErrUnverified, got %v", err)
	}
}

func TestAuditRequestPreservesBothEvidenceFormatsAndExactLimit(t *testing.T) {
	path := auditPath(t)
	const body = `{"source_revision":"pinned","snapshot_root":"source","manifest":{"path":"manifest","bytes":7,"sha256":"m"},"database":{"path":"db","bytes":9007199254740993,"sha256":"d"},"temp_dir":"scratch","owner_id":"Owner-1_x","output":"plan"}`
	padded := body + strings.Repeat(" ", (32<<10)-len(body))
	writeAudit(t, path, padded)
	q, err := ReadAuditRequest(path, "pinned")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(q)
	if err != nil || string(raw) != body {
		t.Fatal("audit wire format changed", err)
	}
	r := q.Request()
	if r.SnapshotRoot != "source" || r.TempDir != "scratch" || r.Manifest != (FileEvidence{Path: "manifest", Bytes: 7, SHA256: "m"}) || r.Database != (FileEvidence{Path: "db", Bytes: 9007199254740993, SHA256: "d"}) {
		t.Fatal("source evidence changed")
	}
	raw, err = json.Marshal(r.Database)
	if err != nil || string(raw) != `{"Path":"db","Bytes":9007199254740993,"SHA256":"d"}` {
		t.Fatal("existing evidence wire format changed", err)
	}
	rejectAudit(t, path, "different")
	writeAudit(t, path, padded+" ")
	rejectAudit(t, path, "pinned")
}

func TestAuditRequestRejectsAmbiguousOrInvalidInput(t *testing.T) {
	path := auditPath(t)
	const valid = `{"source_revision":"pin","owner_id":"owner"}`
	for name, raw := range map[string]string{
		"duplicate":        `{"source_revision":"pin","owner_id":"bad","owner_id":"owner"}`,
		"nested-duplicate": `{"source_revision":"pin","owner_id":"owner","manifest":{"path":"a","p\u0061th":"b"}}`,
		"unknown":          `{"source_revision":"pin","owner_id":"owner","activate":true}`,
		"nested-unknown":   `{"source_revision":"pin","owner_id":"owner","database":{"password":"x"}}`,
		"non-integer-size": `{"source_revision":"pin","owner_id":"owner","database":{"bytes":2.5}}`,
		"trailing":         valid + " {}",
		"malformed":        valid + " !",
		"missing-owner":    `{"source_revision":"pin"}`,
		"missing-revision": `{"owner_id":"owner"}`,
		"invalid-owner":    strings.Replace(valid, `"owner"`, `"a/b"`, 1),
		"unicode-owner":    strings.Replace(valid, `"owner"`, `"甲"`, 1),
		"oversized-owner":  strings.Replace(valid, `"owner"`, `"`+strings.Repeat("a", 129)+`"`, 1),
	} {
		t.Run(name, func(t *testing.T) { writeAudit(t, path, raw); rejectAudit(t, path, "pin") })
	}
	writeAudit(t, path, strings.Replace(valid, `"owner"`, `"`+strings.Repeat("a", 128)+`"`, 1))
	if _, err := ReadAuditRequest(path, "pin"); err != nil {
		t.Fatal(err)
	}
}

func TestAuditRequestRequiresCanonicalPrivateRegularFile(t *testing.T) {
	path := auditPath(t)
	dir := filepath.Dir(path)
	rejectAudit(t, path, "pin")
	writeAudit(t, path, `{"source_revision":"pin","owner_id":"owner"}`)
	if _, err := ReadAuditRequest(path, "pin"); err != nil {
		t.Fatal(err)
	}
	rejectAudit(t, filepath.Base(path), "pin")
	rejectAudit(t, dir+"/./request.json", "pin")
	rejectAudit(t, dir, "pin")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	rejectAudit(t, link, "pin")
	linkedDir := filepath.Join(filepath.Dir(dir), "linked")
	if err := os.Symlink(dir, linkedDir); err != nil {
		t.Fatal(err)
	}
	rejectAudit(t, filepath.Join(linkedDir, "request.json"), "pin")
	for _, p := range []string{path, dir, filepath.Dir(dir)} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		mode := info.Mode().Perm()
		if err = os.Chmod(p, mode|0040); err != nil {
			t.Fatal(err)
		}
		rejectAudit(t, path, "pin")
		if err = os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
}
