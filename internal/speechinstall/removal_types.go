package speechinstall

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
)

const maxRemovalLogicalBytes int64 = maxGenerations * (64 << 30)

type removalIdentity struct {
	Device      uint64 `json:"device"`
	Inode       uint64 `json:"inode"`
	Size        int64  `json:"size"`
	Modified    int64  `json:"modified_ns"`
	ChangedSec  int64  `json:"changed_sec"`
	ChangedNsec int64  `json:"changed_nsec"`
	Mode        uint32 `json:"mode"`
}

type removalTarget struct {
	GenerationID             string                     `json:"generation_id"`
	PreparedSHA256           string                     `json:"prepared_sha256"`
	OriginalInventorySHA256  string                     `json:"original_inventory_sha256"`
	RemainingInventorySHA256 string                     `json:"remaining_inventory_sha256"`
	Files                    []installedFile            `json:"files"`
	Identities               map[string]removalIdentity `json:"identities"`
}
type removalPlan struct {
	Version         int             `json:"version"`
	RootID          string          `json:"root_id"`
	OperationID     string          `json:"operation_id"`
	RequestSHA256   string          `json:"request_sha256"`
	ContractSHA256  string          `json:"contract_sha256"`
	BaseStateSHA256 string          `json:"base_state_sha256"`
	Targets         []removalTarget `json:"targets"`
	Files           int             `json:"files"`
	LogicalBytes    int64           `json:"logical_bytes"`
}
type removalProgress struct {
	Version     int               `json:"version"`
	OperationID string            `json:"operation_id"`
	PlanSHA256  string            `json:"plan_sha256"`
	States      map[string]string `json:"states"`
}
type removalResults struct {
	Version            int               `json:"version"`
	RootID             string            `json:"root_id"`
	OperationID        string            `json:"operation_id"`
	PlanSHA256         string            `json:"plan_sha256"`
	OwnerReceiptSHA256 string            `json:"owner_receipt_sha256"`
	ProgressSHA256     string            `json:"progress_sha256"`
	Phase              string            `json:"phase"`
	Remaining          map[string]string `json:"remaining"`
	Files              int               `json:"files"`
	LogicalBytes       int64             `json:"logical_bytes"`
}
type RemovalProof struct {
	OperationID, PlanSHA256 string
	Generations, Files      int
	LogicalBytes            int64
}

// Removal is bound to exact already-published model originals. It has no
// arbitrary path input and cannot remove a file before the owner disabled
// receipt is confirmed. Its ordinary formatting and JSON reveal no paths.
type Removal struct {
	operation *Operation
	plan      removalPlan
	raw       []byte
	targets   map[string]*verifiedGeneration
	closed    atomic.Bool
	busy      atomic.Bool
	once      sync.Once
}

func (*Removal) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private local speech removal>") }
func (*Removal) MarshalJSON() ([]byte, error) { return nil, problem("private_install_removal") }
func (r *Removal) Close() error {
	if r == nil {
		return nil
	}
	r.once.Do(func() {
		r.closed.Store(true)
		for _, target := range r.targets {
			target.Close()
		}
	})
	return nil
}
func removalKey(generation, path string) string { return generation + ":" + path }
func remainingInventory(original fileInventory, files []installedFile, removed map[string]bool) (fileInventory, error) {
	result := fileInventory{}
	known := map[string]installedFile{}
	for _, item := range files {
		if item.Kind != "file" || !strings.HasPrefix(item.Path, "weights/") || !privateRelative(item.Path) || !validSHA(item.SHA256) || item.Bytes < 0 || known[item.Path].Path != "" {
			return result, problem("install_deletion_manifest_invalid")
		}
		known[item.Path] = item
	}
	found := 0
	for _, item := range original.Entries {
		if expected, ok := known[item.Path]; ok {
			if item != expected {
				return result, problem("install_deletion_manifest_changed")
			}
			found++
			if removed[item.Path] {
				continue
			}
		}
		result.Entries = append(result.Entries, item)
		if item.Kind == "file" {
			result.Bytes += item.Bytes
		}
	}
	if found != len(known) {
		return result, problem("install_deletion_manifest_incomplete")
	}
	for relative := range removed {
		if known[relative].Path == "" {
			return result, problem("install_deletion_manifest_invalid")
		}
	}
	raw, _ := json.Marshal(result.Entries)
	result.SHA256 = sha(raw)
	return result, nil
}

// Rename/restore changes ctime. Only explicit issued-operation recovery may
// re-attest the same inode and full bytes; the fresh snapshot then guards all
// subsequent I/O. A replacement object or modified size/mtime/mode never passes.
func sameRemovalOriginal(a, b removalIdentity) bool {
	a.ChangedSec = b.ChangedSec
	a.ChangedNsec = b.ChangedNsec
	return a == b
}
