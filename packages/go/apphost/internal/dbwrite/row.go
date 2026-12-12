// Package dbwrite verifies single-row outcomes inside apphost transactions.
package dbwrite

import (
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// RequireOne preserves driver errors and uses the caller's domain error
// when a write silently affects fewer or more rows than expected.
func RequireOne(result sql.Result, err error, mismatch error) error {
	if err != nil {
		return err
	}
	if result == nil {
		return mismatch
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return mismatch
	}
	return nil
}

// RequireReference guards reference journal writes and their acknowledgments.
func RequireReference(result sql.Result, err error) error {
	return RequireOne(result, err, fault.New(503, "retention_unconfirmed", "素材引用记录未能完整写入"))
}
