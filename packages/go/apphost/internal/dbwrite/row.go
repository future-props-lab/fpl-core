// Package dbwrite guards apphost reference journal writes.
package dbwrite

import (
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// RequireReference guards reference journal writes and their acknowledgments.
func RequireReference(result sql.Result, err error) error {
	return sqlite.RequireOne(result, err, fault.New(503, "retention_unconfirmed", "素材引用记录未能完整写入"))
}
