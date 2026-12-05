package assistant

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func WorkFileAction(name string) bool { return name == "write_work_file" || name == "write_script" }

// ExecuteWorkFile rechecks the exact private claim and original authority at
// the underlying file CAS. It never retries after an uncertain write result.
func (o OwnedAction) ExecuteWorkFile(ctx context.Context) (json.RawMessage, error) {
	if !WorkFileAction(o.tool) {
		return nil, fault.New(503, "action_unavailable", "此操作执行器尚未就绪")
	}
	if err := ValidateDialogueTool("write_file", o.arguments); err != nil {
		return nil, err
	}
	var args struct {
		Name     string `json:"name"`
		Content  string `json:"content"`
		Expected string `json:"expected_sha256"`
	}
	if err := json.Unmarshal(o.arguments, &args); err != nil {
		return nil, invalidInput()
	}
	kind := "outputs"
	if o.tool == "write_script" {
		kind = "scripts"
	}
	records := o.records.WithAuthorization(o.CheckRunning)
	fact, err := records.WriteFile(ctx, o.conversation, kind, args.Name, strings.NewReader(args.Content), args.Expected)
	if err != nil {
		return nil, err
	}
	return json.Marshal(fact)
}
