package assets

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// NewWithMigrations lets an owning provider append its operational tables to
// this same component ledger. The complete original prefix is mandatory and
// the supplied registry must already be applied; normal open never migrates.
func NewWithMigrations(ctx context.Context, db *sql.DB, root string, registry []sqlite.Migration, policies ...PolicyDeclaration) (*Store, error) {
	base := Migrations()
	if len(registry) < len(base) {
		return nil, fmt.Errorf("资源组件迁移前缀不完整")
	}
	for i, migration := range base {
		if registry[i].ID != migration.ID || registry[i].Checksum() != migration.Checksum() {
			return nil, fmt.Errorf("资源组件迁移前缀不可修改")
		}
	}
	if err := sqlite.Check(ctx, db, "assets", registry); err != nil {
		return nil, err
	}
	return newCheckedStore(db, root, policies...)
}
