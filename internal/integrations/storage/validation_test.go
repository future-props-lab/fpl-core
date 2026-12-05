package storage

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrations/mcpclient"
	"github.com/google/uuid"
)

func validationFixture(t *testing.T, kind string) (*Store, integrations.Configuration, integrations.ValidationFact) {
	t.Helper()
	s, c, _ := configurationFixture(t)
	body := `{"name":"Synthetic tool","url":"http://127.0.0.1:1/unused","enabled":false}`
	path := "tool-apis"
	if kind == "mcp" {
		path = "mcp"
	}
	raw, err := c.Mutate(context.Background(), path, "create", "", json.RawMessage(body))
	if err != nil {
		t.Fatal(err)
	}
	return s, c, integrations.ValidationFact{CheckID: uuid.NewString(), Kind: kind, ResourceID: resultID(t, raw), ResourceName: "Synthetic tool", At: time.Date(2026, 12, 4, 12, 0, 1, 123456789, time.UTC), Summary: "synthetic observation", LatencyMS: 12}
}

func TestValidationConcurrentReceiptIsIdempotentAndRevisionBound(t *testing.T) {
	s, c, fact := validationFixture(t, "tool_api")
	ctx := context.Background()
	code := 204
	fact.OK, fact.StatusCode = true, &code
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			if _, err := s.RecordValidation(ctx, fact); err != nil {
				t.Errorf("concurrent receipt: %v", err)
			}
		})
	}
	wg.Wait()
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM integration_checks").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	row, err := s.Record(ctx, "tool-apis", fact.ResourceID)
	if err != nil || row["revision"] != int64(0) || row["status"] != "healthy" || row["updated_at"] != "2026-12-04T12:00:01.123456Z" || row["enabled"] != false {
		t.Fatal(row, err)
	}
	changed := fact
	changed.Summary = "different observation"
	if _, err = s.RecordValidation(ctx, changed); err == nil {
		t.Fatal("conflicting check adopted")
	}
	if _, err = c.Mutate(ctx, "tool-apis", "update", fact.ResourceID, json.RawMessage(`{"name":"Changed","url":"http://127.0.0.1:1/unused","expected_revision":0}`)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RecordValidation(ctx, fact); err != nil {
		t.Fatal("confirmed history lost after configuration changed", err)
	}
	fact.CheckID = uuid.NewString()
	if _, err = s.RecordValidation(ctx, fact); err == nil {
		t.Fatal("stale new check overwrote current revision")
	}
	row, err = s.Record(ctx, "tool-apis", fact.ResourceID)
	if err != nil || row["status"] != "unchecked" || row["name"] != "Changed" {
		t.Fatal(row, err)
	}
	other, _, _ := configurationFixture(t)
	if _, err = other.RecordValidation(ctx, fact); err == nil {
		t.Fatal("foreign account acquired validation history")
	}
}

func TestMCPValidationReplacesToolsAtomicallyAndFailureRetainsDiscovery(t *testing.T) {
	s, _, fact := validationFixture(t, "mcp")
	ctx := context.Background()
	fact.OK = true
	fact.Discovery = &mcpclient.Discovery{ServerName: "Synthetic MCP", ServerVersion: "1", ProtocolVersion: "2025-11-25", Tools: []mcpclient.Tool{{Name: "echo", InputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"minimum":9007199254740993}}}`)}}}
	if _, err := s.RecordValidation(ctx, fact); err != nil {
		t.Fatal(err)
	}
	tools, err := s.MCPTools(ctx, fact.ResourceID)
	if err != nil || len(tools) != 1 {
		t.Fatal(tools, err)
	}
	raw, _ := json.Marshal(tools)
	if !strings.Contains(string(raw), "9007199254740993") {
		t.Fatal("schema precision changed", string(raw))
	}
	failed := fact
	failed.CheckID, failed.OK, failed.Discovery = uuid.NewString(), false, nil
	failed.At = fact.At.Add(time.Second)
	if _, err = s.RecordValidation(ctx, failed); err != nil {
		t.Fatal(err)
	}
	retained, err := s.MCPTools(ctx, fact.ResourceID)
	if err != nil || !reflect.DeepEqual(retained, tools) {
		t.Fatal("failed discovery replaced retained tools", retained, err)
	}
	row, err := s.Record(ctx, "mcp", fact.ResourceID)
	if err != nil || row["server_name"] != "Synthetic MCP" || row["status"] != "failed" {
		t.Fatal(row, err)
	}
	old := fact
	old.CheckID = uuid.NewString()
	old.Discovery = &mcpclient.Discovery{ServerName: "stale", Tools: []mcpclient.Tool{}}
	if _, err = s.RecordValidation(ctx, old); err != nil {
		t.Fatal(err)
	}
	row, err = s.Record(ctx, "mcp", fact.ResourceID)
	retained, toolErr := s.MCPTools(ctx, fact.ResourceID)
	if err != nil || toolErr != nil || row["status"] != "failed" || row["server_name"] != "Synthetic MCP" || !reflect.DeepEqual(retained, tools) {
		t.Fatal("late recovery regressed current discovery", row, retained, err, toolErr)
	}
	// An actually completed empty discovery clears the previous tool catalog.
	old.CheckID, old.At = uuid.NewString(), failed.At.Add(time.Second)
	if _, err = s.RecordValidation(ctx, old); err != nil {
		t.Fatal(err)
	}
	retained, err = s.MCPTools(ctx, fact.ResourceID)
	if err != nil || len(retained) != 0 {
		t.Fatal(retained, err)
	}
}

func TestValidationProjectionAndCheckRollbackTogether(t *testing.T) {
	s, _, fact := validationFixture(t, "mcp")
	ctx := context.Background()
	fact.OK = true
	fact.Discovery = &mcpclient.Discovery{Tools: []mcpclient.Tool{{Name: "same", InputSchema: json.RawMessage(`{}`)}, {Name: "same", InputSchema: json.RawMessage(`{}`)}}}
	if _, err := s.RecordValidation(ctx, fact); err == nil {
		t.Fatal("duplicate tool names committed")
	}
	assertUnchecked := func() {
		t.Helper()
		row, err := s.Record(ctx, "mcp", fact.ResourceID)
		var n int
		countErr := s.db.QueryRow("SELECT count(*) FROM integration_checks").Scan(&n)
		if err != nil || countErr != nil || n != 0 || row["status"] != "unchecked" {
			t.Fatal("partial validation committed", row, n, err, countErr)
		}
	}
	assertUnchecked()
	fact.Discovery.Tools = fact.Discovery.Tools[:1]
	if _, err := s.db.Exec(`CREATE TRIGGER ignore_check BEFORE INSERT ON integration_checks BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordValidation(ctx, fact); err == nil {
		t.Fatal("ignored check write acknowledged")
	}
	assertUnchecked()
	tools, err := s.MCPTools(ctx, fact.ResourceID)
	if err != nil || len(tools) != 0 {
		t.Fatal("discovery escaped rollback", tools, err)
	}
}

func TestValidationHistoryBoundsRedactionAndReopen(t *testing.T) {
	s, c, fact := validationFixture(t, "tool_api")
	ctx := context.Background()
	if _, err := c.Mutate(ctx, "tool-apis", "update", fact.ResourceID, json.RawMessage(`{"name":"Synthetic tool","url":"http://127.0.0.1:1/unused","expected_revision":0,"sensitive_result":true}`)); err != nil {
		t.Fatal(err)
	}
	fact.ExpectedRevision, fact.SensitiveResult = 1, true
	fact.Summary, fact.LatencyMS = "synthetic-private-detail", -10
	check, err := s.RecordValidation(ctx, fact)
	if err != nil || check.Summary != "敏感工具验证失败，详情已隐藏" || check.LatencyMS != 0 {
		t.Fatal(check, err)
	}
	fact.SensitiveResult = false
	fact.CheckID = uuid.NewString()
	if _, err = s.RecordValidation(ctx, fact); err == nil {
		t.Fatal("incorrect sensitive snapshot accepted")
	}
	fact.SensitiveResult = true
	for i := 1; i <= 205; i++ {
		fact.CheckID = uuid.NewString()
		fact.At = fact.At.Add(time.Second)
		if _, err = s.RecordValidation(ctx, fact); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM integration_checks WHERE resource_kind='tool_api'").Scan(&count); err != nil || count != 200 {
		t.Fatal(count, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, s.root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.RecordValidation(ctx, fact); err != nil {
		t.Fatal("restart lost check idempotency", err)
	}
	plain := fact
	plain.CheckID, plain.Summary, plain.SensitiveResult = uuid.NewString(), strings.Repeat("汉", 501), false
	projected, err := validationCheck(plain)
	if err != nil || len([]rune(projected.Summary)) != 500 {
		t.Fatal("summary truncation changed source semantics", projected, err)
	}
}
