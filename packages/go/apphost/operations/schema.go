package operations

import "github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"

// Migrations is appended explicitly only by providers without a historical
// operation-receipt table. Existing providers retain their immutable prefix.
func Migrations() []sqlite.Migration {
	return []sqlite.Migration{{ID: "core-operation-receipts-go-v1", SQL: `CREATE TABLE project_operation_receipts (
 owner_user_id VARCHAR(128) NOT NULL,
 resource_kind VARCHAR(40) NOT NULL,
 resource_id VARCHAR(64) NOT NULL,
 request_id VARCHAR(64) NOT NULL,
 fingerprint VARCHAR(64) NOT NULL,
 result JSON NOT NULL,
 created_at DATETIME NOT NULL,
 PRIMARY KEY(owner_user_id,resource_kind,resource_id,request_id)
);`}}
}
