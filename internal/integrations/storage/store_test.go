package storage

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"testing"
)

func TestGeneratedMutationSchemaHasOriginalStaticDefaults(t *testing.T) {
	raw, err := os.ReadFile("../mutation-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := contract.New(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = bundle.Normalize("ToolApiCreateIn", []byte(`{"name":"Synthetic","url":"http://127.0.0.1:1234/tool"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err = bundle.Normalize("McpUpdateIn", []byte(`{"name":"Synthetic","transport":"stdio","command":"unused"}`)); err == nil {
		t.Fatal("missing expected revision accepted")
	}
}

func integrationRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}
func TestExplicitIntegrationPreparationAndOpenNeverReplacesMissingOrUsedState(t *testing.T) {
	ctx := context.Background()
	root := integrationRoot(t)
	target := filepath.Join(root, "integrations")
	if _, err := Open(ctx, target); err == nil {
		t.Fatal("Open created missing store")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("missing Open wrote filesystem", err)
	}
	if err := InitializeAccount(ctx, root); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RequireEmpty(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO integration_transfer_receipts(id,result,created_at) VALUES('owned','{}','2026-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	if err = s.RequireEmpty(ctx); err == nil {
		t.Fatal("used store accepted as empty")
	}
	s.Close()
	if err = InitializeAccount(ctx, root); err != nil {
		t.Fatal("explicit recheck existing source", err)
	}
	s, err = Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM integration_transfer_receipts").Scan(&count); err != nil || count != 1 {
		t.Fatal("existing data replaced", count, err)
	}
	if _, err = Create(ctx, target); err == nil {
		t.Fatal("Create overwrote existing database")
	}
}
func TestIntegrationOpenAcceptsExactOriginalSchemaAndKeepsOriginalRecords(t *testing.T) {
	ctx := context.Background()
	root := integrationRoot(t)
	db, err := sqlite.Create(ctx, filepath.Join(root, "integrations.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../../taskstore/testdata/integrations-read.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(fixture)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var name string
	if err = s.db.QueryRow("SELECT name FROM integration_tool_apis WHERE id='tool'").Scan(&name); err != nil || name != "Synthetic tool" {
		t.Fatal(name, err)
	}
	if _, err = s.db.Exec("UPDATE integration_migrations SET checksum='drift'"); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(ctx, root); err == nil {
		t.Fatal("schema drift accepted")
	}
}
func TestExplicitIntegrationPreparationRejectsAmbiguousDirectoryAndCancellation(t *testing.T) {
	ctx := context.Background()
	root := integrationRoot(t)
	target := filepath.Join(root, "integrations")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := InitializeAccount(ctx, root); err == nil {
		t.Fatal("empty existing directory adopted")
	}
	if _, err := os.Lstat(filepath.Join(target, "integrations.sqlite3")); !os.IsNotExist(err) {
		t.Fatal("replacement database created", err)
	}
	other := integrationRoot(t)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := InitializeAccount(cancelled, other); err == nil {
		t.Fatal("cancelled preparation succeeded")
	}
	entries, err := os.ReadDir(other)
	if err != nil || len(entries) != 0 {
		t.Fatal("cancelled staging retained", entries, err)
	}
}
