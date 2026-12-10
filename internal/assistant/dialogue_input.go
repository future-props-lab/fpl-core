package assistant

import (
	"context"
	_ "embed"
	"encoding/json"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

//go:embed dialogue-policy.json
var dialoguePolicyData []byte

type DialogueSnapshot struct {
	Prompt          string
	Images          []string
	ImageGeneration bool
}

// ParseRunInput performs only the provider's pure contract validation. Identity,
// connection, capability preparation and durable admission are separate ports.
func ParseRunInput(raw json.RawMessage) (protocol.AssistantRunInput, error) {
	b, err := input[protocol.AssistantRunInput]("RunCreateIn", raw)
	if err == nil {
		err = validateReferences(b.References)
	}
	return b, err
}

// ValidateRunReferences checks actionable project/import references without a
// SQL write transaction. Other original reference shapes remain untrusted
// prompt data; they do not grant project, file or integration authority.
func (r Records) ValidateRunReferences(ctx context.Context, conversation string, refs []protocol.AssistantReference) error {
	if _, err := r.get(ctx, r.store.db, conversation); err != nil {
		return err
	}
	if err := validateReferences(refs); err != nil {
		return err
	}
	actionable := []protocol.AssistantReference{}
	for _, ref := range refs {
		if ref.Target != nil || ref.Source == "imports" && ref.ID == "file:"+ref.Name {
			actionable = append(actionable, ref)
		}
	}
	return r.validateInstructionReferences(ctx, conversation, actionable)
}

func dialogueImageNames(agent string, refs []protocol.AssistantReference) []string {
	out := []string{}
	if agent != "codex" {
		return out
	}
	seen := map[string]bool{}
	for _, ref := range refs {
		name := ref.Name
		if ref.Target != nil || ref.Source != "imports" || ref.ID != "file:"+name || seen[name] || strings.HasPrefix(name, ".amadeus-") || strings.ContainsRune(name, 0) || path.Base(name) != name || !dialogueImageExtension(name) {
			continue
		}
		out = append(out, name)
		seen[name] = true
	}
	return out
}

func dialogueImageExtension(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".avif", ".bmp", ".gif", ".jpeg", ".jpg", ".png", ".tif", ".tiff", ".webp":
		return true
	}
	return false
}

// BuildDialogueSnapshot consumes the admitted durable RunOut, never a second
// browser history. All history/context/resources remain explicitly untrusted
// data in the original policy; their presence does not grant tool authority.
func BuildDialogueSnapshot(run json.RawMessage, skills map[string]json.RawMessage, mayWrite bool) (DialogueSnapshot, error) {
	raw, err := contracts().Project("RunOut", run)
	if err != nil {
		return DialogueSnapshot{}, fault.New(503, "run_snapshot_invalid", "运行输入快照不符合原契约")
	}
	var stored struct {
		Agent        *string                       `json:"agent_id"`
		Mode         string                        `json:"mode"`
		Images       bool                          `json:"codex_image_generation"`
		Config       map[string]json.RawMessage    `json:"execution_config"`
		Context      []map[string]json.RawMessage  `json:"context"`
		References   []protocol.AssistantReference `json:"references"`
		Capabilities []string                      `json:"capabilities"`
	}
	if err = json.Unmarshal(raw, &stored); err != nil {
		return DialogueSnapshot{}, err
	}
	if stored.Agent == nil {
		return DialogueSnapshot{}, fault.New(409, "legacy_readonly", "旧运行没有原生Agent快照")
	}
	var policies map[string]string
	if err = json.Unmarshal(dialoguePolicyData, &policies); err != nil {
		return DialogueSnapshot{}, err
	}
	imageGeneration := *stored.Agent == "codex" && stored.Mode == "agent" && stored.Images && mayWrite
	policy := policies["image_disabled"]
	if imageGeneration {
		policy = policies["image_enabled"]
	}
	if policy == "" {
		return DialogueSnapshot{}, fault.New(503, "run_snapshot_invalid", "运行提示策略缺失")
	}
	for _, item := range stored.Context {
		delete(item, "selection")
	}
	if skills == nil {
		skills = map[string]json.RawMessage{}
	}
	if stored.Context == nil {
		stored.Context = []map[string]json.RawMessage{}
	}
	if stored.References == nil {
		stored.References = []protocol.AssistantReference{}
	}
	if stored.Capabilities == nil {
		stored.Capabilities = []string{}
	}
	value := func(key string) json.RawMessage {
		if v, ok := stored.Config[key]; ok {
			return v
		}
		return json.RawMessage(`[]`)
	}
	// Reference output includes source defaults/nulls, exactly as model_dump in
	// the original prompt. The storage reference format may omit those nulls.
	encodedRefs, err := json.Marshal(stored.References)
	if err != nil {
		return DialogueSnapshot{}, err
	}
	refs, err := referenceOutput(encodedRefs)
	if err != nil {
		return DialogueSnapshot{}, err
	}
	data, err := jsonio.PythonJSON(map[string]any{"mode": stored.Mode, "messages": value("messages"), "actions": value("actions"), "questions": value("questions"), "context": stored.Context, "references": refs, "selected_capabilities": stored.Capabilities, "skills": skills})
	if err != nil {
		return DialogueSnapshot{}, err
	}
	prompt := policy + "\n" + string(data)
	if utf8.RuneCountInString(prompt) > 400000 {
		return DialogueSnapshot{}, fault.New(422, "input_too_large", "对话上下文过长，请新建会话并携带摘要")
	}
	return DialogueSnapshot{Prompt: prompt, Images: dialogueImageNames(*stored.Agent, stored.References), ImageGeneration: imageGeneration}, nil
}
