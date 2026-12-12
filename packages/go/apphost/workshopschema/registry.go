// Package workshopschema checks and provisions workshop-owned SQLite services.
// The caller owns the embedded history and supplies all application migrations.
package workshopschema

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// MustRegistries decodes a trusted go:embed baseline into a fresh map. It panics
// on inconsistent build inputs. Only the shared Assets sequence is extended.
func MustRegistries(legacy []byte) map[string][]sqlite.Migration {
	var registries map[string][]sqlite.Migration
	if err := json.Unmarshal(legacy, &registries); err != nil {
		panic(err)
	}
	// All six frozen histories include migrations 0001 through 0021. A missing
	// or truncated baseline must not silently acquire a new Assets database.
	const frozenAssets = 21
	prefix := registries["assets"]
	shared := assets.Migrations()
	if len(prefix) < frozenAssets || len(prefix) > len(shared) {
		panic("shared Assets historical schema has an invalid prefix length")
	}
	for i, m := range prefix {
		if m.ID != shared[i].ID || m.Checksum() != shared[i].Checksum() {
			panic("shared Assets historical schema differs from application baseline")
		}
	}
	registries["assets"] = shared
	return registries
}

func validService(name string) bool {
	return name != "." && filepath.IsLocal(name) && !strings.ContainsAny(name, "/\\\x00")
}

// Open verifies an existing, fully migrated service. Startup never provisions
// files or upgrades older stores. The caller owns the returned handle.
func Open(ctx context.Context, root, service string, registries map[string][]sqlite.Migration) (*sql.DB, error) {
	registry, ok := registries[service]
	if !ok || !validService(service) {
		return nil, fmt.Errorf("服务数据库不归本应用管理")
	}
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, service, "service.db"), false)
	if err != nil {
		return nil, err
	}
	if err = sqlite.Check(ctx, db, service, registry); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Initialize is only for explicit provisioning in a private staging directory.
// Check every service before creating any. As with any staging failure, discard
// the stage if a later filesystem or SQL operation fails.
func Initialize(ctx context.Context, root string, registries map[string][]sqlite.Migration) error {
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return err
	}
	names := slices.Sorted(maps.Keys(registries))
	if len(names) == 0 {
		return fmt.Errorf("未登记服务数据库")
	}
	for _, name := range names {
		if !validService(name) {
			return fmt.Errorf("服务数据库名称无效")
		}
		dir := filepath.Join(root, name)
		if _, err := os.Lstat(dir); err == nil {
			return &os.PathError{Op: "mkdir", Path: dir, Err: os.ErrExist}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	for _, name := range names {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
		db, err := sqlite.Create(ctx, filepath.Join(dir, "service.db"))
		if err != nil {
			return err
		}
		err = sqlite.Apply(ctx, db, name, registries[name])
		closeErr := db.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
