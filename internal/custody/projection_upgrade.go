package custody

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/apphost/assets"
	"github.com/future-props-lab/fpl-kit/lifecycle"
	"github.com/future-props-lab/fpl-kit/privatefile"
	"github.com/future-props-lab/fpl-kit/sqlite"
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
	old := append(assets.Migrations(), Migrations()[:1]...)
	if e = sqlite.Check(ctx, db, "assets", old); e != nil {
		return e
	}
	if e = checkTables(ctx, db, false); e != nil {
		return e
	}
	if e = sqlite.Apply(ctx, db, "assets", Registry()); e != nil {
		return e
	}
	return errors.Join(check(ctx, db), ctx.Err())
}
