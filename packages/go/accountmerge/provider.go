// Package accountmerge coordinates provider-owned, stopped account transfers.
// Providers receive only a private staging tree, never another app's database.
package accountmerge

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type Provider struct {
	App, Service, Projects string
	Port                   int
	Open                   func(context.Context, string, string) (*sql.DB, error)
	// Tables holding service authorizations must never follow projects.
	Restricted []string
	// Provider-owned immutable evidence retains its original issuer attribution.
	PreserveOwnership         []string
	PrepareTransfer           func(context.Context, string, string, string) error
	LegacyInitializeDatabases func(context.Context, string) error
	LegacyInitializeRoot      func(context.Context, string) error
	UpgradeBusiness           func(context.Context, string) error
	LegacyCopyDatabases       func(context.Context, string, string, string, string) error
}
type Report struct {
	Projects, Files, Conversations, Providers, Tasks int
	Renames                                          []string
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func rename(ctx context.Context, tx *sql.Tx, table, field, source, target string, report *Report) error {
	q := quote(table)
	f := quote(field)
	rows, e := tx.QueryContext(ctx, "SELECT id,"+f+",owner_user_id FROM "+q+" WHERE owner_user_id IN (?,?) ORDER BY id", source, target)
	if e != nil {
		return e
	}
	defer rows.Close()
	type item struct{ id, title string }
	var items []item
	used := map[string]bool{}
	for rows.Next() {
		var i item
		var owner string
		if e = rows.Scan(&i.id, &i.title, &owner); e != nil {
			return e
		}
		if owner == source {
			items = append(items, i)
		} else {
			used[strings.ToLower(i.title)] = true
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if field == "title" {
		report.Projects += len(items)
	}
	for _, i := range items {
		next := i.title
		for n := 1; used[strings.ToLower(next)]; n++ {
			next = fmt.Sprintf("%s（迁入 %d）", i.title, n)
		}
		used[strings.ToLower(next)] = true
		if next != i.title {
			if _, e = tx.ExecContext(ctx, "UPDATE "+q+" SET "+f+"=? WHERE id=? AND owner_user_id=?", next, i.id, source); e != nil {
				return e
			}
			report.Renames = append(report.Renames, i.title+" → "+next)
		}
	}
	return nil
}

func (p Provider) transfer(ctx context.Context, root, source, target string, report *Report) error {
	for _, svc := range []string{p.Service, "assets", "rendering"} {
		db, e := p.Open(ctx, root, svc)
		if e != nil {
			return e
		}
		e = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
			if _, e := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); e != nil {
				return e
			}
			if svc == p.Service {
				if e := rename(ctx, tx, p.Projects, "title", source, target, report); e != nil {
					return e
				}
			}
			if svc == "assets" {
				if e := rename(ctx, tx, "visual_asset_folders", "name", source, target, report); e != nil {
					return e
				}
				if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM visual_assets WHERE owner_user_id=?", source).Scan(&report.Files); e != nil {
					return e
				}
				var n int
				if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM visual_assets WHERE owner_user_id=? AND storage_version>2", source).Scan(&n); e != nil || n != 0 {
					return fmt.Errorf("需要先完成外部原件迁入")
				}
			}
			// Only recognized ownership columns in the provider's checked schema are
			// mutable. Author attribution, sharing membership and login grants stay put.
			rows, e := tx.QueryContext(ctx, `SELECT t.name,c.name FROM sqlite_schema t,pragma_table_info(t.name) c
 WHERE t.type='table' AND c.name IN ('owner_user_id','owner_id','owner') ORDER BY t.name`)
			if e != nil {
				return e
			}
			defer rows.Close()
			var pairs [][2]string
			for rows.Next() {
				var x [2]string
				if e = rows.Scan(&x[0], &x[1]); e != nil {
					return e
				}
				pairs = append(pairs, x)
			}
			if e = rows.Err(); e != nil {
				return e
			}
			for _, x := range pairs {
				t, c := quote(x[0]), quote(x[1])
				if slices.Contains(p.PreserveOwnership, x[0]) {
					continue
				}
				if slices.Contains(p.Restricted, x[0]) {
					var n int
					if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+t+" WHERE "+c+"=?", source).Scan(&n); e != nil || n != 0 {
						return fmt.Errorf("请先解除外部关联 %s", x[0])
					}
					continue
				}
				if _, e = tx.ExecContext(ctx, "UPDATE "+t+" SET "+c+"=? WHERE "+c+"=?", target, source); e != nil {
					return e
				}
			}
			var invalid int
			if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&invalid); e != nil || invalid != 0 {
				return fmt.Errorf("引用校验未通过")
			}
			return nil
		})
		closeErr := db.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	src := filepath.Join(root, "assets", "accounts", source)
	if _, e := os.Lstat(src); os.IsNotExist(e) && report.Files == 0 {
		return nil
	}
	return moveTree(src, filepath.Join(root, "assets", "accounts", target))
}

func moveTree(src, dst string) error {
	entries, e := os.ReadDir(src)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(dst, 0700); e != nil {
		return e
	}
	for _, f := range entries {
		a, b := filepath.Join(src, f.Name()), filepath.Join(dst, f.Name())
		if f.IsDir() {
			if e = moveTree(a, b); e != nil {
				return e
			}
			continue
		}
		if _, e = os.Lstat(b); !os.IsNotExist(e) {
			return fmt.Errorf("原件路径冲突")
		}
		if e = os.Rename(a, b); e != nil {
			return e
		}
	}
	return os.Remove(src)
}
