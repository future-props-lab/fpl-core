package identity

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func sourceGateReceipt(digest string) SourceImportReceipt {
	r := SourceImportReceipt{Schema: 1, SourceSHA: digest, Tables: map[string]int64{}}
	for _, table := range sourceIdentityTables {
		r.Tables[table] = 0
	}
	r.Tables["users"] = 2
	return r
}
func TestSourceImportDigestsFreshAndFirstAdminRemainEmpty(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	digests, err := s.SourceImportDigests(ctx)
	if err != nil || len(digests) != 0 {
		t.Fatal("fresh identity blocked", err)
	}
	proof, _, err := s.FirstAdminProof(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BootstrapFirstAdmin(ctx, FirstAdminRequest{Token: proof, Username: "first-admin", Password: "synthetic-first-password"}, "test", nil, nil); err != nil {
		t.Fatal(err)
	}
	if digests, err = s.SourceImportDigests(ctx); err != nil || len(digests) != 0 {
		t.Fatal("first admin became source import", err)
	}
}
func TestSourceImportDigestsValidateAndRemainReadOnly(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	digest := strings.Repeat("a", 64)
	raw, err := json.Marshal(sourceGateReceipt(digest))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, "INSERT INTO identity_go_snapshot_imports VALUES(?,?,?)", digest, string(raw), "2026-01-01 00:00:00"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		digests, err := s.SourceImportDigests(ctx)
		if err != nil || len(digests) != 1 || digests[0] != digest {
			t.Fatal("receipt not observed", err)
		}
	}
	var after string
	if err := s.db.QueryRowContext(ctx, "SELECT receipt FROM identity_go_snapshot_imports").Scan(&after); err != nil || after != string(raw) {
		t.Fatal("receipt modified", err)
	}
}
func TestSourceImportDigestsRejectCorruptOrAmbiguousReceipt(t *testing.T) {
	cases := map[string]func(*SourceImportReceipt){"version": func(r *SourceImportReceipt) { r.Schema = 2 }, "different-sha": func(r *SourceImportReceipt) { r.SourceSHA = strings.Repeat("b", 64) }, "missing-table": func(r *SourceImportReceipt) { delete(r.Tables, "auth_sessions") }, "unknown-table": func(r *SourceImportReceipt) { r.Tables["extra"] = 0 }, "negative": func(r *SourceImportReceipt) { r.Tables["auth_sessions"] = -1 }, "zero-users": func(r *SourceImportReceipt) { r.Tables["users"] = 0 }}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			digest := strings.Repeat("a", 64)
			r := sourceGateReceipt(digest)
			mutate(&r)
			raw, _ := json.Marshal(r)
			s.db.Exec("INSERT INTO identity_go_snapshot_imports VALUES(?,?,?)", digest, string(raw), "synthetic")
			if values, err := s.SourceImportDigests(context.Background()); err == nil || values != nil {
				t.Fatal("corrupt receipt accepted")
			}
		})
	}
	for _, raw := range []string{`{"schema_version":1,"schema_version":1,"source_sha256":"` + strings.Repeat("a", 64) + `","tables":{}}`, `{"schema_version":1,"source_sha256":"` + strings.Repeat("a", 64) + `","tables":{"users":1,"users":2}}`, `null`, `{"schema_version":1,"source_sha256":null,"tables":{}}`, strings.Repeat("x", 65537)} {
		s, _ := testStore(t)
		s.db.Exec("INSERT INTO identity_go_snapshot_imports VALUES(?,?,?)", strings.Repeat("a", 64), raw, "synthetic")
		if _, err := s.SourceImportDigests(context.Background()); err == nil {
			t.Fatal("invalid JSON receipt accepted")
		}
	}
	s, _ := testStore(t)
	r := sourceGateReceipt(strings.Repeat("A", 64))
	raw, _ := json.Marshal(r)
	s.db.Exec("INSERT INTO identity_go_snapshot_imports VALUES(?,?,?)", r.SourceSHA, string(raw), "synthetic")
	if _, err := s.SourceImportDigests(context.Background()); err == nil {
		t.Fatal("noncanonical digest accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.SourceImportDigests(ctx); err != context.Canceled {
		t.Fatal(err)
	}
}
