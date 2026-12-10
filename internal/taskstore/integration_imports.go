package taskstore

import (
	"context"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// ResourceImports reads only the tenant's committed original install receipts.
// Unknown tasks and download caches never manufacture installed associations.
func (s *Store) ResourceImports(ctx context.Context) ([]protocol.ResourceImportReceipt, error) {
	out := []protocol.ResourceImportReceipt{}
	db, err := s.integrationReadSource(ctx)
	if err != nil {
		return nil, err
	}
	if db == nil {
		return out, nil
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT result FROM integration_transfer_receipts WHERE substr(id,1,17)='resource-library:' ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var receipt protocol.ResourceImportReceipt
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := decodeLibraryJSON(raw, &receipt); err != nil {
			return nil, err
		}
		if receipt.ID == "" || receipt.Resources == nil {
			return nil, fmt.Errorf("资源导入回执不完整")
		}
		for i := range receipt.Resources {
			if receipt.Resources[i].Targets == nil {
				receipt.Resources[i].Targets = []string{}
			}
		}
		out = append(out, receipt)
	}
	return out, rows.Err()
}
