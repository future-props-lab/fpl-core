package tenants

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// PrepareFirstAdmin creates the proof's reserved real account profile. Its
// narrow intent permits recovery after an identity transaction rolled back;
// another prepared account or any business content must never be adopted.
func (m *Manager) PrepareFirstAdmin(ctx context.Context, a protocol.Account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.stopping || a.ID == "" || a.Legacy || a.Role != "admin" {
		return fmt.Errorf("首管理员存储不能在此状态准备")
	}
	target := m.location(a)
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		return m.prepareLocked(ctx, a, "first-admin")
	} else if err != nil {
		return err
	}
	if _, err := privatefile.CheckRoot(target); err != nil {
		return err
	}
	raw, err := privatefile.Read(filepath.Join(m.root, "provisioning", key(a.ID)+".json"), 4096)
	if err != nil {
		return err
	}
	var prepared intent
	if json.Unmarshal(raw, &prepared) != nil || prepared.Schema != 1 || prepared.AccountID != a.ID || prepared.Status != "prepared" || prepared.MigrationSource != "first-admin" {
		return fmt.Errorf("已有账号目录不属于此首管理员准备")
	}
	raw, err = privatefile.Read(filepath.Join(target, "profile.json"), 4096)
	if err != nil {
		return err
	}
	var p profile
	if json.Unmarshal(raw, &p) != nil || p.Schema != 1 || p.AccountID != a.ID {
		return fmt.Errorf("首管理员目录归属不一致")
	}
	store, err := taskstore.Open(ctx, filepath.Join(target, "state"))
	if err != nil {
		return err
	}
	defer store.Close()
	if err = store.RequireEmpty(ctx); err != nil {
		return err
	}
	chats, err := assistant.Open(ctx, filepath.Join(target, "amadeus"))
	if err != nil {
		return err
	}
	defer chats.Close()
	if err = chats.RequireEmpty(ctx); err != nil {
		return err
	}
	integrations, err := integrationstorage.Open(ctx, filepath.Join(target, "integrations"))
	if err != nil {
		return err
	}
	defer integrations.Close()
	if err = integrations.RequireEmpty(ctx); err != nil {
		return err
	}
	return requireVideoResultsEmpty(ctx, target, store)
}
