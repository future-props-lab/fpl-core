package sqlite

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
)

func TestRequireOnePreservesWriteAndCountErrors(t *testing.T) {
	mismatch := errors.New("revision changed")
	failure := errors.New("failed execution")
	if err := RequireOne(driver.RowsAffected(1), failure, mismatch); err != failure {
		t.Fatalf("lost execution error: %v", err)
	}
	if err := RequireOne(driver.ResultNoRows, nil, mismatch); err == nil || err == mismatch {
		t.Fatalf("lost driver count error: %v", err)
	}
	if err := RequireOne(driver.RowsAffected(1), nil, mismatch); err != nil {
		t.Fatal(err)
	}
	for _, r := range []sql.Result{nil, driver.RowsAffected(0), driver.RowsAffected(2)} {
		if err := RequireOne(r, nil, mismatch); err != mismatch {
			t.Fatalf("lost domain error: %v", err)
		}
		if err := RequireOne(r, nil, nil); err == nil {
			t.Fatal("missing mismatch must not report success")
		}
	}
}
