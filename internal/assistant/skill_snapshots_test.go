package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestOwnedSkillSnapshotKeepsConnectionAndOnlyCurrentRunCanWrite(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	owned := admit(t, r, c, "pin-test")
	var before string
	if err := s.db.QueryRowContext(ctx, "SELECT execution_config FROM amadeus_runs WHERE id=?", owned.id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	skills := map[string]json.RawMessage{"selected": json.RawMessage(`{"name":"中文技能","version":"v2","content":"固定正文","path":"SKILL.md"}`)}
	if err := owned.StoreSkillSnapshots(ctx, skills); err != nil {
		t.Fatal(err)
	}
	var after string
	s.db.QueryRowContext(ctx, "SELECT execution_config FROM amadeus_runs WHERE id=?", owned.id).Scan(&after)
	var a, b map[string]json.RawMessage
	json.Unmarshal([]byte(before), &a)
	json.Unmarshal([]byte(after), &b)
	for key, v := range a {
		if key != "skills" && string(v) != string(b[key]) {
			t.Fatalf("lost %s", key)
		}
	}
	if !strings.Contains(after, "固定正文") {
		t.Fatal(after)
	}
	for _, bad := range []map[string]json.RawMessage{
		{"../escape": skills["selected"]},
		{"selected": json.RawMessage(`{"name":"bad","version":"latest","content":"x","path":"SKILL.md"}`)},
		{"selected": json.RawMessage(`{"name":"bad","version":"v1","content":"x","path":"other.md"}`)},
	} {
		if err := owned.StoreSkillSnapshots(ctx, bad); err == nil {
			t.Fatal("invalid snapshot accepted")
		}
	}
	_, err := owned.Finish(ctx, "completed", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = owned.StoreSkillSnapshots(ctx, skills); err == nil {
		t.Fatal("retired owner changed skills")
	}
}
