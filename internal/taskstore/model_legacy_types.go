package taskstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

const legacyModelPrefix = ".model-legacy-interrupted-v1-"
const legacyModelConversionKey = "go_legacy_model_interruption_v1"
const maxLegacyModelTask = 64 << 20
const maxLegacyModelArchive = 128 << 20

type legacyModelArchive struct {
	Version         int    `json:"version"`
	TaskID          string `json:"task_id"`
	Binding         string `json:"binding"`
	TaskSHA256      string `json:"task_sha256"`
	OutcomeSHA256   string `json:"outcome_sha256"`
	OriginalTask    []byte `json:"original_task_base64"`
	OriginalOutcome []byte `json:"original_outcome_base64"`
}
type legacyModelMarker struct {
	Version       int    `json:"version"`
	Binding       string `json:"binding"`
	ArchiveSHA256 string `json:"archive_sha256"`
	TaskSHA256    string `json:"task_sha256"`
	OutcomeSHA256 string `json:"outcome_sha256"`
}
type legacyModelAuditState struct {
	root, id, code string
	record         legacyModelArchive
	raw            []byte
	sha            string
}

// LegacyModelAudit is an account-private maintenance proposal, not a live
// execution/confirmation capability. Its state cannot be rebuilt from a summary.
type LegacyModelAudit struct{ state *legacyModelAuditState }

func (LegacyModelAudit) Format(s fmt.State, _ rune) { fmt.Fprint(s, "<private legacy model audit>") }
func (LegacyModelAudit) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("private legacy model audit cannot be serialized")
}

type LegacyModelAuditSummary struct {
	Eligible                    bool
	Code, TaskID, ArchiveSHA256 string
}

func (a LegacyModelAudit) Summary() LegacyModelAuditSummary {
	if a.state == nil {
		return LegacyModelAuditSummary{Code: "legacy_model_audit_missing"}
	}
	return LegacyModelAuditSummary{Eligible: a.state.code == "", Code: a.state.code, TaskID: a.state.id, ArchiveSHA256: a.state.sha}
}

type LegacyModelConversion struct{ TaskID, ArchiveSHA256, State string }

func legacyModelHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func legacyModelEncode(record legacyModelArchive) ([]byte, string, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return nil, "", err
	}
	raw = append(raw, '\n')
	return raw, legacyModelHash(raw), nil
}
