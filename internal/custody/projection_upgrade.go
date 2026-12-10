package custody

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Upgrade is explicit, offline maintenance. Only this component's exact old
// registry may gain the appended projection table. Open never calls Upgrade.
func Upgrade(ctx context.Context, root string) error {
	root, e := privatefile.CheckRoot(root)
	if e != nil {
		return e
	}
	raw, e := privatefile.Read(filepath.Join(root, "custody.json"), 1024)
	if e != nil {
		return e
	}
	if string(raw) != "{\"schema_version\":1,\"service\":\"fpl-custody\"}\n" {
		return fmt.Errorf("custody根标识无效")
	}
	if _, e = privatefile.CheckRoot(filepath.Join(root, "objects")); e != nil {
		return e
	}
	lock, e := lifecycle.AcquireNamed(root, ".custody.lock")
	if e != nil {
		return e
	}
	defer lock.Close()
	db, e := sqlite.Open(ctx, filepath.Join(root, "custody.sqlite3"), false)
	if e != nil {
		return e
	}
	defer db.Close()
	if e = check(ctx, db); e == nil {
		return nil
	}
	matched := 0
	for n := len(Migrations()) - 1; n >= 1; n-- {
		old := append(assets.Migrations(), Migrations()[:n]...)
		if sqlite.Check(ctx, db, "assets", old) == nil {
			matched = n
			break
		}
	}
	if matched == 0 {
		return fmt.Errorf("custody旧账本无法核对")
	}
	if e = checkTables(ctx, db, false); e != nil {
		return e
	}
	if matched >= 2 {
		rows, err := db.QueryContext(ctx, "SELECT owner,application,asset_id,resource_kind,resource_id,resource_revision,mode,provider_receipt_sha256,plan_sha256,binding_sha256,binding FROM custody_provider_projections LIMIT 0")
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	if e = sqlite.Apply(ctx, db, "assets", Registry()); e != nil {
		return e
	}
	return errors.Join(check(ctx, db), ctx.Err())
}
