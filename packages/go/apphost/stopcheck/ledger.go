// Package stopcheck evaluates the ledgers selected by a provider before shutdown.
package stopcheck

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// Ledger is declared by a provider that already owns the database handle.
// Core supplies only the query mechanism, never application-specific tables,
// terminal state policies, sibling paths or schema discovery.
type Ledger struct {
	DB            *sql.DB
	Table, Column string
	Terminal      []string
}

var ledgerIdentifier = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func Ledgers(ctx context.Context, checks []Ledger) ([]protocol.LifecycleBlocker, error) {
	out := []protocol.LifecycleBlocker{}
	for _, check := range checks {
		if check.DB == nil || !ledgerIdentifier.MatchString(check.Table) || !ledgerIdentifier.MatchString(check.Column) || len(check.Terminal) == 0 {
			return nil, fmt.Errorf("提供方生命周期账本声明无效")
		}
		placeholders := make([]string, len(check.Terminal))
		args := make([]any, len(check.Terminal))
		for i, v := range check.Terminal {
			placeholders[i] = "?"
			args[i] = v
		}
		rows, err := check.DB.QueryContext(ctx, "SELECT DISTINCT "+check.Column+" FROM "+check.Table+" WHERE "+check.Column+" IS NULL OR "+check.Column+" NOT IN ("+strings.Join(placeholders, ",")+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var state sql.NullString
			if err := rows.Scan(&state); err != nil {
				rows.Close()
				return nil, err
			}
			v := "unknown"
			if state.Valid {
				v = state.String
			}
			out = append(out, protocol.LifecycleBlocker{Kind: check.Table, Error: v})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
