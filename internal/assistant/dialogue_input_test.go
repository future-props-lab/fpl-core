package assistant

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestDialogueInputMatchesOriginalPolicyAndFrozenPromptData(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-dialogue-inputs.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Run             json.RawMessage            `json:"run"`
		Skills          map[string]json.RawMessage `json:"skills"`
		MayWrite        bool                       `json:"may_write"`
		Policy          string                     `json:"policy"`
		Payload         any                        `json:"payload"`
		Images          []string                   `json:"images"`
		ImageGeneration bool                       `json:"image_generation"`
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, row := range cases {
		original := string(row.Run)
		got, err := BuildDialogueSnapshot(row.Run, row.Skills, row.MayWrite)
		if err != nil {
			t.Fatal(err)
		}
		policy, payload, ok := strings.Cut(got.Prompt, "\n")
		if !ok || policy != row.Policy {
			t.Fatal("original authority policy changed", policy, row.Policy)
		}
		var data any
		if err = json.Unmarshal([]byte(payload), &data); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(data, row.Payload) || !reflect.DeepEqual(got.Images, row.Images) || got.ImageGeneration != row.ImageGeneration {
			t.Fatal("frozen dialogue inputs changed", data, row.Payload, got.Images, row.Images)
		}
		if string(row.Run) != original {
			t.Fatal("prompt construction changed durable input")
		}
		if strings.Contains(got.Prompt, "private_selection") {
			t.Fatal("selection was sent without original filtering")
		}
	}
}

func TestDialoguePromptUsesAdmittedHistoryAndEnforcesOriginalSizeLimit(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	if _, err := r.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: revision(0), Role: "user", Content: "原始消息"}); err != nil {
		t.Fatal(err)
	}
	o := admit(t, r, c, "boot")
	if _, err := r.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: revision(1), Role: "user", Content: "后来消息"}); err != nil {
		t.Fatal(err)
	}
	detail, err := r.Run(ctx, c.ID, o.id)
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := BuildDialogueSnapshot(detail.Run, nil, true)
	if err != nil || !strings.Contains(prompt.Prompt, "原始消息") || strings.Contains(prompt.Prompt, "后来消息") {
		t.Fatal("prompt read live browser history instead of admission snapshot", err)
	}
	var value map[string]json.RawMessage
	json.Unmarshal(detail.Run, &value)
	value["execution_config"] = json.RawMessage(`{"messages":[{"content":"` + strings.Repeat("字", 400001) + `"}]}`)
	raw, _ := json.Marshal(value)
	_, err = BuildDialogueSnapshot(raw, nil, true)
	requireCode(t, err, "input_too_large")
}

func TestRunReferenceChecksKeepGenericContextAsUntrustedData(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	generic := protocol.AssistantReference{ID: "window", Application: "app", Name: "窗口", Source: "selection", Value: "ordinary text"}
	if err := r.ValidateRunReferences(ctx, c.ID, []protocol.AssistantReference{generic}); err != nil {
		t.Fatal("original generic context was removed", err)
	}
	ref := protocol.AssistantReference{ID: "selection", Application: "app", Name: "slide", Target: &protocol.AssistantTarget{ProjectResource: "presentation", ProjectID: "project", ElementKind: "slide", ElementID: "slide"}}
	err := r.ValidateRunReferences(ctx, c.ID, []protocol.AssistantReference{ref})
	requireCode(t, err, "project_reader_unavailable")
	err = r.WithProjectReader(func(context.Context, string, string) (bool, error) { return false, nil }).ValidateRunReferences(ctx, c.ID, []protocol.AssistantReference{ref})
	requireCode(t, err, "reference_unavailable")
	if _, err = ParseRunInput(json.RawMessage(`{"agent_id":"unknown"}`)); err == nil {
		t.Fatal("invalid agent parsed")
	}
}

func TestDialogueToolContractsRejectUnknownArgumentsAndKeepSourceMetadataDetached(t *testing.T) {
	for _, row := range []struct {
		name, raw string
		valid     bool
	}{
		{"files", `{}`, true},
		{"files", `{"account":"forged"}`, false},
		{"call", `{"operation":"presentation.list_projects","arguments":{}}`, true},
		{"call", `{"operation":"presentation.list_projects","arguments":[]}`, false},
		{"write_file", `{"name":"output.txt","content":"正文"}`, true},
		{"write_file", `{"name":"output.txt"}`, false},
		{"integration", `{"id":"toolapi:synthetic","revision":1,"input":{}}`, true},
		{"integration", `{"id":"toolapi:synthetic","revision":true,"input":{}}`, false},
		{"integration", `{"id":"toolapi:synthetic","revision":1.5,"input":{}}`, false},
		{"unknown_tool", `{}`, false},
		{"operations", `null`, false},
	} {
		err := ValidateDialogueTool(row.name, json.RawMessage(row.raw))
		if (err == nil) != row.valid {
			t.Fatal(row.name, row.raw, err)
		}
	}
	first := DialogueToolCatalog()
	if len(first) != 10 {
		t.Fatal("source tool set changed", len(first))
	}
	copy(first[0], []byte(`{"mutated":true}`))
	if strings.Contains(string(DialogueToolCatalog()[0]), "mutated") {
		t.Fatal("caller mutated shared tool authority")
	}
}
