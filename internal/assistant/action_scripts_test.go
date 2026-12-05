package assistant

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func approveScript(t *testing.T, r Records, conversation string, args map[string]any) OwnedAction {
	t.Helper()
	ctx := context.Background()
	body, _ := json.Marshal(map[string]any{"tool_name": "run_script", "arguments": args})
	raw, err := r.Propose(ctx, conversation, body)
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		ID   string `json:"id"`
		Hash string `json:"arguments_sha256"`
	}
	json.Unmarshal(raw, &a)
	body, _ = json.Marshal(map[string]any{"approve": true, "arguments_sha256": a.Hash})
	if _, err = r.Decide(ctx, conversation, a.ID, body); err != nil {
		t.Fatal(err)
	}
	owned, _, err := r.ClaimApprovedAction(ctx, conversation, a.ID, "script-prepare-test", func(name string) bool { return name == "run_script" })
	if err != nil {
		t.Fatal(err)
	}
	return owned
}
func TestOwnedScriptPreparationPinsApprovedBytesAndRejectsChangedFile(t *testing.T) {
	_, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	source := "print('批准脚本')\n"
	fact, err := r.WriteFile(ctx, c.ID, "scripts", "source.py", strings.NewReader(source), "")
	if err != nil {
		t.Fatal(err)
	}
	owned := approveScript(t, r, c.ID, map[string]any{"kind": "python", "name": "source.py", "sha256": fact.SHA256})
	plan, err := owned.PrepareScript(ctx)
	if err != nil || string(plan.Data) != source || plan.Workspace != filepath.Join(root, "workspaces", c.ID) || plan.SHA256 != fact.SHA256 {
		t.Fatal(plan.Kind, string(plan.Data), err)
	}
	if _, err = r.WriteFile(ctx, c.ID, "scripts", "source.py", strings.NewReader("changed"), fact.SHA256); err != nil {
		t.Fatal(err)
	}
	if string(plan.Data) != source {
		t.Fatal("prepared approval bytes changed")
	}
	if _, err = owned.PrepareScript(ctx); err == nil {
		t.Fatal("changed script read without approval")
	}
}
func TestOwnedScriptPreparationUsesOriginalScopeAndRejectsUnsafeTempDirectory(t *testing.T) {
	for _, kind := range []string{"scope-injection", "temp-link", "script-limit"} {
		t.Run(kind, func(t *testing.T) {
			_, r, root := fixture(t)
			ctx := context.Background()
			c, _ := r.Create(ctx)
			args := map[string]any{"kind": "shell", "command": "printf hello", "sha256": strings.Repeat("a", 64)}
			switch kind {
			case "scope-injection":
				args["workspace"] = "/not-owned"
			case "temp-link":
				workspace := filepath.Join(root, "workspaces", c.ID)
				os.MkdirAll(workspace, 0700)
				outside := t.TempDir()
				os.Symlink(outside, filepath.Join(workspace, "tmp"))
			case "script-limit":
				fact, err := r.WriteFile(ctx, c.ID, "scripts", "long.py", strings.NewReader(strings.Repeat("字", 40000)), "")
				if err != nil {
					t.Fatal(err)
				}
				args = map[string]any{"kind": "python", "name": "long.py", "sha256": fact.SHA256}
			}
			owned := approveScript(t, r, c.ID, args)
			if _, err := owned.PrepareScript(ctx); err == nil {
				t.Fatal("unsafe/incompatible script scope prepared")
			}
		})
	}
}
