package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// ForcedStop records explicit operator consent, not a successful task result.
// The next exclusive provider boot consumes it without deleting task ledgers.
type ForcedStop struct {
	Schema      int    `json:"schema_version"`
	ID          string `json:"id"`
	At          string `json:"at"`
	State       string `json:"state"`
	Previous    State  `json:"previous"`
	RecoveredAt string `json:"recovered_at,omitempty"`
	CancelledAt string `json:"cancelled_at,omitempty"`
}

func PendingForcedStop(root string, id Identity) (*ForcedStop, error) {
	checked, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	root = checked
	if !validIdentity(id) {
		return nil, fmt.Errorf("强制停止恢复身份不完整")
	}
	raw, err := privatefile.Read(filepath.Join(root, "go-force-stop.json"), 16<<10)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var proof ForcedStop
	if json.Unmarshal(raw, &proof) != nil || proof.Schema != 1 || len(proof.ID) != 36 || proof.Previous.Service != id.Service ||
		proof.Previous.Instance != id.Instance || proof.Previous.RootSHA256 != rootDigest(root) || proof.Previous.Runtime != "go" ||
		proof.Previous.Schema != 1 || !proof.Previous.Running || proof.Previous.PID < 2 || len(proof.Previous.Boot) < 32 || !validOrigin(proof.Previous.Origin) {
		return nil, fmt.Errorf("强制停止记录归属或格式不匹配")
	}
	if proof.State == "recovered" || proof.State == "cancelled" {
		return nil, nil
	}
	if proof.State != "pending" {
		return nil, fmt.Errorf("强制停止记录阶段无效")
	}
	return &proof, nil
}

// CompleteForcedStop is called only by a provider holding its exclusive data
// lock, after it restored editor admission for a new boot.
func CompleteForcedStop(root string, id Identity, proof *ForcedStop) error {
	if proof == nil {
		return fmt.Errorf("强制停止恢复记录缺失")
	}
	current, err := PendingForcedStop(root, id)
	if err != nil {
		return err
	}
	if current == nil {
		return nil
	}
	if current.ID != proof.ID {
		return fmt.Errorf("强制停止记录已变化")
	}
	current.State = "recovered"
	current.RecoveredAt = time.Now().UTC().Format(time.RFC3339Nano)
	return privatefile.JSON(filepath.Join(root, "go-force-stop.json"), current)
}
