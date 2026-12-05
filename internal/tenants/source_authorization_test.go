package tenants

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceAuthorizationDigestDoesNotReleaseBusiness(t *testing.T) {
	root, m := sourceGateFixture(t)
	if _, err := SourceAuthorizationDigest(root); err == nil {
		t.Fatal("missing preparation was accepted")
	}
	sha := strings.Repeat("a", 64)
	if err := m.BeginSourceImport(context.Background(), sha); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "provisioning", sourceImportGateName)
	before, _ := os.ReadFile(path)
	actual, err := SourceAuthorizationDigest(root)
	if err != nil || actual != sha {
		t.Fatal("preparing digest unavailable", err)
	}
	expectSourceGate(t, CheckSourceImportGate(root), "source_import_pending")
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("authorization check mutated gate")
	}
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"kind":"source-import","state":"ready","identity_source_sha256":"`+sha+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := SourceAuthorizationDigest(root); err == nil {
		t.Fatal("invented release state was accepted")
	}
}
