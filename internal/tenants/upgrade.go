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
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Upgrade is explicit offline maintenance. It verifies the existing profile
// and reserves its runtime lock before preparing assistant and integration stores.
// Normal service startup never creates a missing database or directory.
func (m *Manager) Upgrade(ctx context.Context, a protocol.Account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || a.ID == "" || m.opened[a.ID] != nil {
		return fmt.Errorf("账号存储不能在此状态升级")
	}
	root := m.location(a)
	if _, err := privatefile.CheckRoot(root); err != nil {
		return err
	}
	raw, err := privatefile.Read(filepath.Join(root, "profile.json"), 4096)
	if err != nil {
		return err
	}
	var p profile
	if json.Unmarshal(raw, &p) != nil || p.Schema != 1 || p.AccountID != a.ID {
		return fmt.Errorf("账号存储归属不匹配")
	}
	store, err := taskstore.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		return err
	}
	defer store.Close()
	if err = upgradeVideoResults(ctx, root, store); err != nil {
		return err
	}
	dir := filepath.Join(root, "amadeus")
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		if err = os.Mkdir(dir, 0700); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := privatefile.CheckRoot(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, "amadeus.sqlite3")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		s, err := assistant.Create(ctx, dir)
		if err != nil {
			return err
		}
		if err = s.Close(); err != nil {
			return err
		}
		return integrationstorage.InitializeAccount(ctx, root)
	} else if err != nil {
		return err
	}
	db, err := sqlite.Open(ctx, path, false)
	if err != nil {
		return err
	}
	if err = assistant.Initialize(ctx, db); err != nil {
		db.Close()
		return err
	}
	if err = db.Close(); err != nil {
		return err
	}
	return integrationstorage.InitializeAccount(ctx, root)
}
