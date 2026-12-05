package assistant

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	guuid "github.com/google/uuid"
)

const actionOutcomePrefix = ".go-action-outcome-"
const actionOutcomeSchema = 1

// This account-private receipt contains a lease digest, never the live lease or
// approved arguments. It retains an observed result, not permission to execute.
type actionOutcomeReceipt struct {
	Schema       int             `json:"schema_version"`
	ActionID     string          `json:"action_id"`
	Conversation string          `json:"conversation_id"`
	Owner        string          `json:"owner_user_id"`
	User         string          `json:"user_id"`
	Boot         string          `json:"boot_id"`
	Lease        string          `json:"lease_digest"`
	Tool         string          `json:"tool_name"`
	ArgumentsSHA string          `json:"arguments_sha256"`
	Status       string          `json:"status"`
	Result       json.RawMessage `json:"result"`
	RecordedAt   string          `json:"recorded_at"`
}

var actionOutcomeLocks [64]sync.Mutex

func actionOutcomeLock(root, id string) *sync.Mutex {
	sum := sha256.Sum256([]byte(root + "\x00" + id))
	return &actionOutcomeLocks[int(sum[0])%len(actionOutcomeLocks)]
}
func actionOutcomePath(root, id string) (string, error) {
	parsed, err := guuid.Parse(id)
	if err != nil || parsed.String() != id {
		return "", fault.New(422, "invalid_action_outcome", "动作结果编号无效")
	}
	return filepath.Join(root, actionOutcomePrefix+id+".json"), nil
}
func actionResult(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) > 8<<20 || !json.Valid(raw) {
		return nil, invalidInput()
	}
	// Compact RawMessage preserves dynamic integers, decimal spellings and
	// string data without expanding HTML characters beyond the result limit.
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, err
	}
	return compact.Bytes(), nil
}
func validOutcomeStatus(status string) bool {
	return status == "completed" || status == "failed" || status == "unknown" || status == "cancelled"
}
func readActionOutcome(path string) (actionOutcomeReceipt, error) {
	var receipt actionOutcomeReceipt
	raw, err := privatefile.Read(path, (8<<20)+(64<<10))
	if err != nil {
		return receipt, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&receipt); err != nil {
		return receipt, fault.New(422, "invalid_action_outcome", "动作结果回执无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF || receipt.Schema != actionOutcomeSchema || receipt.Owner == "" || receipt.User == "" || receipt.Conversation == "" || receipt.Boot == "" || len(receipt.Boot) > 200 || receipt.RecordedAt == "" || len(receipt.Lease) != 64 || len(receipt.ArgumentsSHA) != 64 || receipt.Tool == "" || !validOutcomeStatus(receipt.Status) {
		return receipt, fault.New(422, "invalid_action_outcome", "动作结果回执版本或范围无效")
	}
	if _, err = actionOutcomePath(filepath.Dir(path), receipt.ActionID); err != nil {
		return receipt, err
	}
	normalized, err := actionResult(receipt.Result)
	if err != nil {
		return receipt, err
	}
	receipt.Result = normalized
	return receipt, nil
}
func sameActionOutcome(a, b actionOutcomeReceipt) bool {
	a.RecordedAt = ""
	b.RecordedAt = ""
	x, xerr := encodeActionOutcome(a)
	y, yerr := encodeActionOutcome(b)
	return xerr == nil && yerr == nil && bytes.Equal(x, y)
}
func encodeActionOutcome(receipt actionOutcomeReceipt) ([]byte, error) {
	var raw bytes.Buffer
	encoder := json.NewEncoder(&raw)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(receipt); err != nil {
		return nil, err
	}
	return raw.Bytes(), nil
}
func writeActionOutcome(path string, receipt actionOutcomeReceipt) error {
	raw, err := encodeActionOutcome(receipt)
	if err != nil {
		return err
	}
	return privatefile.Write(path, raw)
}
func removeActionOutcome(root, path string) error {
	if filepath.Dir(path) != root || !strings.HasPrefix(filepath.Base(path), actionOutcomePrefix) {
		return fmt.Errorf("动作回执路径无效")
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	directory, err := os.Open(root)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
