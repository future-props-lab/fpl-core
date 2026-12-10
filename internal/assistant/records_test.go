package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func fixture(t *testing.T) (*Store, Records, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := Create(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	r, err := s.Records("account-a", "account-a")
	if err != nil {
		t.Fatal(err)
	}
	return s, r, root
}
func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var f *fault.Error
	if !errors.As(err, &f) || f.Code != code {
		t.Fatalf("wanted %s, got %v", code, err)
	}
}
func revision(n int64) *int64 { return &n }
func TestConversationCASOwnershipUnicodeAndRestart(t *testing.T) {
	s, r, root := fixture(t)
	ctx := context.Background()
	c, err := r.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.ExecutorKind != "code-agent" || c.Revision != 0 || c.Title != "新对话" || strings.HasSuffix(c.CreatedAt, "Z") {
		t.Fatal(c)
	}
	ref := protocol.AssistantReference{ID: "selection", Application: "dsh-presentation-workshop", Name: "一页", Target: &protocol.AssistantTarget{ProjectResource: "presentation", ProjectID: "deck", ElementKind: "slide_element", ElementID: "text", ParentID: ptr("page")}}
	text := strings.Repeat("字", 47) + "\n尾部"
	var wg sync.WaitGroup
	success := 0
	conflicts := 0
	var mu sync.Mutex
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: revision(0), Role: "user", Content: text, References: []protocol.AssistantReference{ref}})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				success++
			} else {
				var f *fault.Error
				if errors.As(err, &f) && f.Code == "revision_conflict" && f.CurrentRevision != nil && *f.CurrentRevision == 1 {
					conflicts++
				} else {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if success != 1 || conflicts != 1 {
		t.Fatal(success, conflicts)
	}
	detail, err := r.Detail(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) != 1 || detail.Conversation.Title != strings.Repeat("字", 47)+" " || detail.Conversation.Revision != 1 || !strings.Contains(string(detail.Messages[0].References), `"thumbnail":null`) {
		t.Fatalf("%+v", detail)
	}
	var storedReferences string
	if err := s.db.QueryRowContext(ctx, "SELECT references_json FROM amadeus_messages WHERE id=?", detail.Messages[0].ID).Scan(&storedReferences); err != nil || strings.Contains(storedReferences, "thumbnail") {
		t.Fatal("storage must retain original exclude-none shape", storedReferences, err)
	}
	if _, err = r.Pin(ctx, c.ID, detail.Messages[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if d, err := r.Detail(ctx, c.ID); err != nil || !d.Messages[0].Pinned || d.Conversation.Revision != 1 {
		t.Fatal(d, err)
	}
	for _, pair := range [][2]string{{"account-b", "account-b"}, {"account-a", "account-b"}, {"account-b", "account-a"}} {
		other, _ := s.Records(pair[0], pair[1])
		_, err := other.Detail(ctx, c.ID)
		requireCode(t, err, "not_found")
		_, err = other.Patch(ctx, c.ID, protocol.ConversationPatch{ExpectedRevision: revision(1), Title: ptr("stolen")})
		requireCode(t, err, "not_found")
	}
	if err = s.RequireEmpty(ctx); err == nil {
		t.Fatal("assistant data considered empty")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	r2, _ := reopened.Records("account-a", "account-a")
	d, err := r2.Detail(ctx, c.ID)
	if err != nil || len(d.Messages) != 1 || !d.Messages[0].Pinned {
		t.Fatal(d, err)
	}
}
func ptr(v string) *string { return &v }
func TestStrictInputAndLegacyWriteRules(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	for _, raw := range []string{`null`, `{}`, `{"expected_revision":null,"role":"user","content":"x"}`, `{"expected_revision":0,"role":"user","content":"x","owner_user_id":"other"}`, `{"expected_revision":0,"role":"user","content":"x","references":null}`, `{"expected_revision":0,"role":"user","content":"x","references":[{}]}`, `{"expected_revision":0,"role":"user","content":"x","references":[{"id":"r","application":"a","name":"n","target":{"project_resource":"video","project_id":"p","element_kind":"slide","element_id":"e"}}]}`} {
		_, err := r.Invoke(ctx, "assistant.message", protocol.AssistantRequest{ConversationID: c.ID, Input: json.RawMessage(raw)})
		requireCode(t, err, "validation")
	}
	_, err := r.Invoke(ctx, "assistant.pin", protocol.AssistantRequest{ConversationID: c.ID, Input: json.RawMessage(`{}`)})
	requireCode(t, err, "validation")
	_, err = r.Invoke(ctx, "assistant.server-owned", protocol.AssistantRequest{})
	requireCode(t, err, "server_owned_run")
	if _, err = s.db.ExecContext(ctx, "UPDATE amadeus_conversations SET executor_kind='legacy-pi' WHERE id=?", c.ID); err != nil {
		t.Fatal(err)
	}
	_, err = r.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: revision(0), Role: "user", Content: "x"})
	requireCode(t, err, "legacy_readonly")
	// The original service allows renaming an archived conversation, while its
	// messages and execution remain read only.
	_, err = r.Patch(ctx, c.ID, protocol.ConversationPatch{ExpectedRevision: revision(0), Title: ptr("归档")})
	if err != nil {
		t.Fatal(err)
	}
}
func seedRun(t *testing.T, s *Store, c protocol.Conversation) {
	t.Helper()
	ctx := context.Background()
	now := "2026-12-05 00:00:00.000000"
	_, err := s.db.ExecContext(ctx, `INSERT INTO amadeus_runs(id,conversation_id,owner_user_id,user_id,agent_id,agent_model,execution_config,model_id,mode,source_run_id,status,active_owner_key,context_json,references_json,capabilities_json,partial_text,last_event_sequence,heartbeat_at,error_message,response_message_id,created_at,updated_at,finished_at,input_ready_at) VALUES('run',?,'account-a','account-a','codex','synthetic-model','{"service_tier":"fast","usage":{"total_tokens":9007199254740993}}','','agent',NULL,'running','owned-key','[{"projectResource":"presentation","projectId":"deck","title":"旧标题"},{"projectResource":"presentation","projectId":"deck","title":" 新标题 "},{"projectResource":"thought","projectId":"notes"}]','[]','[]','部分输出',1,?,NULL,NULL,?,?,NULL,?)`, c.ID, now, now, now, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO amadeus_messages(id,conversation_id,owner_user_id,role,content,references_json,run_id,status,created_at,pinned) VALUES('message',?,'account-a','user','待发送正文','[]','run','sending','2026-12-05 00:00:00',0)`,
		`INSERT INTO amadeus_actions(id,conversation_id,owner_user_id,user_id,tool_name,arguments_json,arguments_sha256,status,result_json,run_id,created_at,updated_at) VALUES('approval',?,'account-a','account-a','edit','{"precise":9007199254740993}','hash','pending',NULL,'run','2026-12-05 00:00:00','2026-12-05 00:00:00')`,
		`INSERT INTO amadeus_questions(id,conversation_id,run_id,owner_user_id,user_id,tool_call_id,prompt,options_json,allow_text,status,answer_json,created_at,updated_at) VALUES('question',?,'run','account-a','account-a','call','选择','[]',1,'pending',NULL,'2026-12-05 00:00:00','2026-12-05 00:00:00')`,
	} {
		if _, err := s.db.ExecContext(ctx, statement, c.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{
		`INSERT INTO amadeus_run_events VALUES('event','run','account-a',1,'text','{"text":"部分输出"}','key','2026-12-05 00:00:00')`,
		`INSERT INTO amadeus_run_instructions VALUES('instruction','run','account-a','request','message','body-hash','待发送正文','sending','dispatch',1,'2026-12-05 00:00:00')`,
		`INSERT INTO amadeus_native_jobs VALUES('native','account-a','native-request','paid-operation','payload-hash','{}','unknown','old-worker','old-lease',NULL,NULL,NULL,'unknown','结果待核对',1,'2026-12-05 00:00:00','2026-12-05 00:00:00')`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
}
func TestHistoryPreservesApprovalsInstructionsUnknownJobsWithoutReplay(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	seedRun(t, s, c)
	for range 3 {
		items, err := r.List(ctx)
		if err != nil || len(items) != 1 || len(items[0].Projects) != 2 || items[0].Projects[0].Title != "新标题" {
			t.Fatal(items, err)
		}
		detail, err := r.Detail(ctx, c.ID)
		if err != nil || len(detail.Actions) != 1 || len(detail.Questions) != 1 || !strings.Contains(string(detail.Actions[0]), "9007199254740993") || !strings.Contains(string(detail.Questions[0]), `"allow_text":true`) {
			t.Fatal(detail, err)
		}
		active, err := r.Active(ctx)
		if err != nil || active == nil || active.CanReceive || len(active.Events) != 1 || len(active.Instructions) != 1 || !strings.Contains(string(active.Run), "9007199254740993") || strings.Contains(string(active.Run), "owner_user_id") {
			t.Fatal(active, err)
		}
		history, err := r.History(ctx, c.ID)
		if err != nil || len(history) != 1 {
			t.Fatal(history, err)
		}
	}
	var status, lease string
	if err := s.db.QueryRowContext(ctx, "SELECT status,lease_id FROM amadeus_native_jobs WHERE id='native'").Scan(&status, &lease); err != nil || status != "unknown" || lease != "old-lease" {
		t.Fatal(status, lease, err)
	}
	var revision int
	if err := s.db.QueryRowContext(ctx, "SELECT revision FROM amadeus_conversations WHERE id=?", c.ID).Scan(&revision); err != nil || revision != 0 {
		t.Fatal(revision, err)
	}
	other, _ := s.Records("account-b", "account-b")
	if active, err := other.Active(ctx); err != nil || active != nil {
		t.Fatal(active, err)
	}
	_, err := other.Run(ctx, c.ID, "run")
	requireCode(t, err, "not_found")
}
func TestOriginalSchemaUpgradeAndDriftFailClosed(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	if _, err := Open(ctx, root); err == nil {
		t.Fatal("missing DB initialized")
	}
	path := filepath.Join(root, "amadeus.sqlite3")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("missing DB manufactured")
	}
	db, err := sqlite.Create(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = sqlite.Apply(ctx, db, "amadeus", Migrations()[:1]); err != nil {
		t.Fatal(err)
	}
	if err = Check(ctx, db); err == nil {
		t.Fatal("old schema accepted")
	}
	if err = Initialize(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err = Check(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE _fpl_service_schema SET checksum='drift' WHERE position=0")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err = Initialize(ctx, db); err == nil {
		t.Fatal("drift silently adopted")
	}
}
