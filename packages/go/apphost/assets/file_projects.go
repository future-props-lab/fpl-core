package assets

import (
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// ScanFileProjects consumes and closes the id/title rows returned by QueryContext.
// The workshop query owns visibility and ordering. Never return a partial list.
func ScanFileProjects(rows *sql.Rows, err error) ([]protocol.FileProjectSummary, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []protocol.FileProjectSummary{}
	for rows.Next() {
		var item protocol.FileProjectSummary
		if err := rows.Scan(&item.ID, &item.Title); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
