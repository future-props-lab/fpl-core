package sqlite

import (
	"database/sql"
	"errors"
)

// RequireOne preserves driver errors and uses the caller's domain error
// when a write silently affects fewer or more rows than expected.
func RequireOne(result sql.Result, err error, mismatch error) error {
	if err != nil {
		return err
	}
	if result != nil {
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 1 {
			return nil
		}
	}
	if mismatch == nil {
		return errors.New("expected exactly one affected row")
	}
	return mismatch
}
