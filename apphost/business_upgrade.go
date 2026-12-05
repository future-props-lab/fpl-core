package apphost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const businessUpgradeRecord = "go-business-upgrade.json"
const businessUpgradeBackups = "go-business-upgrade-backups"

type businessMigration struct {
	ID       string `json:"id"`
	Checksum string `json:"checksum"`
}
type businessDatabase struct {
	Service string              `json:"service"`
	Before  []businessMigration `json:"before"`
	After   []businessMigration `json:"after"`
	SHA256  string              `json:"backup_sha256"`
	Mode    uint32              `json:"mode"`
}
type businessUpgrade struct {
	Schema      int                `json:"schema_version"`
	Application string             `json:"application_id"`
	Instance    string             `json:"instance"`
	ID          string             `json:"id"`
	State       string             `json:"state"`
	Databases   []businessDatabase `json:"databases"`
}

func businessName(s string) bool {
	if len(s) == 0 || len(s) > 80 {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func businessHistory(migrations []sqlite.Migration) []businessMigration {
	out := make([]businessMigration, len(migrations))
	for i, m := range migrations {
		out[i] = businessMigration{m.ID, m.Checksum()}
	}
	return out
}
func readBusinessUpgrade(root string) (*businessUpgrade, error) {
	raw, err := privatefile.Read(filepath.Join(root, businessUpgradeRecord), 1<<20)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("业务升级回执不可用")
	}
	var record businessUpgrade
	if json.Unmarshal(raw, &record) != nil || record.Schema != 1 || record.Application == "" || record.Instance == "" || !businessName(record.ID) || len(record.Databases) == 0 || len(record.Databases) > 32 {
		return nil, fmt.Errorf("业务升级回执无效")
	}
	if record.State != "applying" && record.State != "complete" && record.State != "rolled-back" {
		return nil, fmt.Errorf("业务升级回执状态无效")
	}
	seen := map[string]bool{}
	for _, item := range record.Databases {
		if !businessName(item.Service) || seen[item.Service] || !businessDigest(item.SHA256) || item.Mode&0077 != 0 || item.Mode&0600 != 0600 || item.Mode&^0777 != 0 || len(item.Before) == 0 || len(item.After) < len(item.Before) {
			return nil, fmt.Errorf("业务升级数据库清单无效")
		}
		seen[item.Service] = true
		ids := map[string]bool{}
		for i, migration := range item.After {
			if migration.ID == "" || ids[migration.ID] || !businessDigest(migration.Checksum) || (i < len(item.Before) && item.Before[i] != migration) {
				return nil, fmt.Errorf("业务升级注册清单无效")
			}
			ids[migration.ID] = true
		}
	}
	return &record, nil
}

// CheckBusinessUpgrade is a read-only startup fence. Call after acquiring the
// provider lifecycle lock and before opening any business store or recovery worker.
// Only an explicit stopped upgrade may settle an interrupted multi-database change.
func CheckBusinessUpgrade(root string) error {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return err
	}
	record, err := readBusinessUpgrade(root)
	if err != nil {
		return err
	}
	if record != nil && record.State == "applying" {
		return fmt.Errorf("业务升级尚未结算；请停服后显式执行 upgrade，禁止启动混合版本")
	}
	if record != nil {
		owner, err := (Definition{ApplicationID: record.Application}).owned(root)
		if err != nil || owner.Instance != record.Instance {
			return fmt.Errorf("业务升级回执不属于当前实例")
		}
	}
	return nil
}

// UpgradeBusiness upgrades only explicitly owned Go roots, never adopts a legacy
// installation or initializes missing stores. Each service is <root>/<service>/service.db.
// The provider supplies its immutable historical prefix plus appended migrations.
// This method owns the lifecycle lock; callers must not already hold that lock.
func UpgradeBusiness(ctx context.Context, root, application string, registries map[string][]sqlite.Migration) error {
	return upgradeBusiness(ctx, root, application, registries, nil)
}

func upgradeBusiness(ctx context.Context, root, application string, registries map[string][]sqlite.Migration, afterApply func(string) error) error {
	definition := Definition{ApplicationID: application}
	owner, err := definition.owned(root)
	if err != nil {
		return err
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if current, err := definition.owned(root); err != nil || current != owner {
		return fmt.Errorf("业务升级期间应用归属发生变化")
	}
	prior, err := readBusinessUpgrade(root)
	if err != nil {
		return err
	}
	if prior != nil {
		if prior.Application != application || prior.Instance != owner.Instance {
			return fmt.Errorf("业务升级回执不属于当前实例")
		}
		if prior.State == "applying" {
			if err := rollbackBusiness(ctx, root, prior); err != nil {
				return err
			}
		}
	}
	if len(registries) == 0 || len(registries) > 32 {
		return fmt.Errorf("业务升级注册表为空或过大")
	}
	names := make([]string, 0, len(registries))
	for name, migrations := range registries {
		if !businessName(name) || len(migrations) == 0 {
			return fmt.Errorf("业务升级服务或注册表无效")
		}
		seen := map[string]bool{}
		for _, m := range migrations {
			if m.ID == "" || seen[m.ID] {
				return fmt.Errorf("业务升级迁移标识无效")
			}
			seen[m.ID] = true
		}
		names = append(names, name)
	}
	sort.Strings(names)
	record := businessUpgrade{Schema: 1, Application: application, Instance: owner.Instance, State: "applying"}
	changed := false
	// Inspect every store before checkpointing or copying any of them.
	for _, name := range names {
		path := filepath.Join(root, name, "service.db")
		if err := checkBusinessSidecars(path); err != nil {
			return fmt.Errorf("业务数据库 %s 的旁文件不可用", name)
		}
		db, err := sqlite.Open(ctx, path, true)
		if err != nil {
			return fmt.Errorf("业务数据库 %s 不可用", name)
		}
		count, checkErr := checkBusinessPrefix(ctx, db, name, registries[name])
		closeErr := db.Close()
		if checkErr != nil || closeErr != nil {
			return fmt.Errorf("业务数据库 %s 的注册表、完整性或外键核验失败", name)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0600 != 0600 {
			return fmt.Errorf("业务数据库 %s 不是可升级的私有原件", name)
		}
		history := businessHistory(registries[name])
		record.Databases = append(record.Databases, businessDatabase{Service: name, Before: history[:count], After: history, Mode: uint32(info.Mode().Perm())})
		changed = changed || count < len(history)
	}
	if !changed {
		return nil
	}
	if err := prepareBusinessBackups(ctx, root, &record); err != nil {
		return err
	}
	// No original schema is changed until all durable backups and their exact
	// registered histories have been published in this private intent.
	if err := privatefile.JSON(filepath.Join(root, businessUpgradeRecord), record); err != nil {
		return err
	}
	applyErr := func() error {
		for _, item := range record.Databases {
			if len(item.Before) == len(item.After) {
				continue
			}
			db, err := sqlite.Open(ctx, filepath.Join(root, item.Service, "service.db"), false)
			if err != nil {
				return fmt.Errorf("业务数据库 %s 无法升级", item.Service)
			}
			err = sqlite.Apply(ctx, db, item.Service, registries[item.Service])
			if err == nil {
				err = sqlite.Check(ctx, db, item.Service, registries[item.Service])
			}
			if err == nil {
				err = checkBusinessIntegrity(ctx, db)
			}
			closeErr := db.Close()
			if err != nil || closeErr != nil {
				return fmt.Errorf("业务数据库 %s 升级未确认", item.Service)
			}
			if afterApply != nil {
				if err := afterApply(item.Service); err != nil {
					return err
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		record.State = "complete"
		return privatefile.JSON(filepath.Join(root, businessUpgradeRecord), record)
	}()
	if applyErr == nil {
		return nil
	}
	record.State = "applying"
	// Cancellation never skips rollback. Failed rollback leaves the intent and
	// all snapshots in place; startup remains fenced until explicit recovery.
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	if err := rollbackBusiness(recovery, root, &record); err != nil {
		return errors.Join(applyErr, err)
	}
	return fmt.Errorf("业务升级失败，已恢复原数据库；私有备份保留: %w", applyErr)
}

func checkBusinessPrefix(ctx context.Context, db *sql.DB, service string, migrations []sqlite.Migration) (int, error) {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM _fpl_service_schema").Scan(&count); err != nil || count <= 0 || count > len(migrations) {
		return 0, fmt.Errorf("未登记、空白或未知版本数据库")
	}
	if err := sqlite.Check(ctx, db, service, migrations[:count]); err != nil {
		return 0, err
	}
	return count, checkBusinessIntegrity(ctx, db)
}
func checkBusinessIntegrity(ctx context.Context, db *sql.DB) error {
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return fmt.Errorf("数据库完整性核验失败")
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return fmt.Errorf("数据库外键核验失败")
	}
	return rows.Err()
}
