package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
)

type Migration struct {
	ID  string `json:"id"`
	SQL string `json:"sql"`
}

func (m Migration) Checksum() string {
	sum := sha256.Sum256([]byte(m.SQL))
	return hex.EncodeToString(sum[:])
}

const ledgerSQL = `CREATE TABLE IF NOT EXISTS _fpl_service_schema (
 position INTEGER PRIMARY KEY, service TEXT NOT NULL,
 version TEXT NOT NULL UNIQUE, checksum TEXT NOT NULL)`

type reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func history(ctx context.Context, db reader) ([][4]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT CAST(position AS TEXT),service,version,checksum FROM _fpl_service_schema ORDER BY position")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result [][4]string
	for rows.Next() {
		var row [4]string
		if err := rows.Scan(&row[0], &row[1], &row[2], &row[3]); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func validate(rows [][4]string, service string, migrations []Migration, complete bool) error {
	if len(rows) > len(migrations) || (complete && len(rows) != len(migrations)) {
		return fmt.Errorf("迁移数量与提供方注册表不一致")
	}
	for i, row := range rows {
		expected := [4]string{fmt.Sprint(i), service, migrations[i].ID, migrations[i].Checksum()}
		if row != expected {
			return fmt.Errorf("迁移登记漂移或数据库归属错误，位置 %d", i)
		}
	}
	return nil
}

// Check never creates a table, changes schema, or treats missing storage as initialized.
func Check(ctx context.Context, db *sql.DB, service string, migrations []Migration) error {
	rows, err := history(ctx, db)
	if err != nil {
		return err
	}
	return validate(rows, service, migrations, true)
}

// Apply is called only by an explicit maintenance command, never by server startup.
func Apply(ctx context.Context, db *sql.DB, service string, migrations []Migration) error {
	return Transaction(ctx, db, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name!='_fpl_service_schema'").Scan(&count); err != nil {
			return err
		}
		var registered int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='_fpl_service_schema'").Scan(&registered); err != nil {
			return err
		}
		if registered == 0 && count != 0 {
			return fmt.Errorf("未登记的数据库必须通过显式导入处理")
		}
		if _, err := tx.ExecContext(ctx, ledgerSQL); err != nil {
			return err
		}
		rows, err := history(ctx, tx)
		if err != nil {
			return err
		}
		if err := validate(rows, service, migrations, false); err != nil {
			return err
		}
		for position := len(rows); position < len(migrations); position++ {
			m := migrations[position]
			if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
				return fmt.Errorf("迁移 %s 执行失败: %w", m.ID, err)
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO _fpl_service_schema(position,service,version,checksum) VALUES(?,?,?,?)", position, service, m.ID, m.Checksum()); err != nil {
				return err
			}
		}
		return nil
	})
}
