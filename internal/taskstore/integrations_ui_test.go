package taskstore

import (
	"context"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/integrationsui"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegrationCatalogReadsCanonicalPersistedRecordsWithoutSecrets(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	directory := filepath.Join(filepath.Dir(root), "integrations")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Create(ctx, filepath.Join(directory, "integrations.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fixture, err := os.ReadFile("testdata/integrations-read.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(fixture)); err != nil {
		t.Fatal(err)
	}
	imports, err := s.ResourceImports(ctx)
	if err != nil || len(imports) != 1 || imports[0].SourceID != "removed-source" || len(imports[0].Resources) != 1 || imports[0].Resources[0].IntegrationID != "skill" || len(imports[0].Resources[0].Targets) != 4 {
		t.Fatalf("preserved receipt: %+v %v", imports, err)
	}
	service := integrationsui.Service{Repository: s}
	for _, row := range []struct{ kind, want string }{{"tool-apis", "Synthetic tool"}, {"mcp", "Synthetic MCP"}, {"skills", "Synthetic skill"}} {
		raw, err := service.Catalog(ctx, row.kind)
		if err != nil {
			t.Fatal(row.kind, err)
		}
		text := string(raw)
		if !strings.Contains(text, row.want) || strings.Contains(text, "PRIVATE_") || strings.Contains(text, "CIPHERTEXT") || strings.Contains(text, "Foreign owner") {
			t.Fatal(row.kind, text)
		}
		if row.kind == "tool-apis" && (!strings.Contains(text, `"has_secret":true`) || !strings.Contains(text, "敏感服务详情已隐藏") || !strings.Contains(text, `"failed_count":1`) || !strings.Contains(text, "2026-01-02T03:04:05.123456Z")) {
			t.Fatal(text)
		}
		if row.kind == "mcp" && (!strings.Contains(text, `"tool_count":1`) || !strings.Contains(text, `"primary_count":1`) || !strings.Contains(text, `"has_bearer_token":true`)) {
			t.Fatal(text)
		}
		if row.kind == "skills" && (!strings.Contains(text, `"version_count":1`) || !strings.Contains(text, `"draft_count":1`)) {
			t.Fatal(text)
		}
	}
	if _, err := db.ExecContext(ctx, `UPDATE integration_migrations SET checksum='drift'`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Catalog(ctx, "mcp"); err == nil {
		t.Fatal("schema drift became empty catalog")
	}
}
func TestIntegrationExistingUnavailableStoreNeverBecomesEmptyCatalog(t *testing.T) {
	s, root := testStore(t)
	if err := os.Mkdir(filepath.Join(filepath.Dir(root), "integrations"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IntegrationRecords(context.Background(), "tool-apis"); err == nil {
		t.Fatal("missing existing database accepted")
	}
}
func TestIntegrationValidationAttemptsArePagedUnknownReceiptsWithoutResubmission(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	for i := 0; i < 102; i++ {
		r := request(fmt.Sprintf("validation-%d", i))
		r.Kind = "integration"
		r.Model = "mcp"
		r.ConnectionID = "connection"
		task, _, err := s.Admit(ctx, r, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Transition(ctx, task.ID, "queued", func(task *Task) error { task.Status = "interrupted"; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.IntegrationValidationAttempts(ctx, 0)
	if err != nil || len(first.Items) != 100 || !first.HasMore {
		t.Fatalf("%+v %v", first, err)
	}
	tail, err := s.IntegrationValidationAttempts(ctx, 100)
	if err != nil || len(tail.Items) != 2 || tail.HasMore {
		t.Fatalf("%+v %v", tail, err)
	}
	for _, item := range append(first.Items, tail.Items...) {
		if item.Status != "unknown" || item.Released || item.Kind != "mcp.validate" || item.ConnectionID != "connection" {
			t.Fatal(item)
		}
		task, err := s.Task(ctx, item.ID)
		if err != nil || task.Status != "interrupted" {
			t.Fatalf("read altered receipt: %+v %v", task, err)
		}
	}
}
