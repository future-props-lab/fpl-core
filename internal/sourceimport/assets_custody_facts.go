package sourceimport

import (
	"context"
	"encoding/json"
	"slices"
	"unicode/utf8"
)

// VisitCustodyFacts streams complete SQLite typed rows. It reads no originals
// and grants no permission. Unknown tables with a valid exact owner are archived
// as opaque facts; unclassified rows still require the global archive gate.
// visit must not call Snapshot.Close synchronously while holding this read.
func (p AssetsPlan) VisitCustodyFacts(ctx context.Context, visit func(AssetsCustodyFact) error) error {
	if p.state == nil || p.state.snapshot == nil || visit == nil {
		return assetsInvalid()
	}
	d := p.state.snapshot.disk
	d.mu.RLock()
	defer d.mu.RUnlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if d.verify() != nil {
		return assetsInvalid()
	}
	names := make([]string, 0, len(p.state.snapshot.tables))
	for name := range p.state.snapshot.tables {
		if name != "_fpl_service_schema" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		known := p.state.snapshot.tables[name].Known
		err := p.state.snapshot.eachFact(ctx, name, func(f assetsFact) error {
			if f.text("owner_user_id") != p.state.owner {
				return nil
			}
			if d.verify() != nil {
				return assetsInvalid()
			}
			raw, err := json.Marshal(f)
			if err != nil {
				return assetsInvalid()
			}
			if err = visit(AssetsCustodyFact{Source: p.state.source, PlanSHA256: p.state.summary.PlanSHA256, OwnerID: p.state.owner, Table: name, RowSHA256: f.SHA256, KnownTable: known, TypedRow: raw}); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.verify() != nil {
				return assetsInvalid()
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if d.verify() != nil {
		return assetsInvalid()
	}
	return nil
}

// AssetsArchiveScope identifies complete provider table facts, not a physical
// SQLite backup or permission to activate any account/application.
const AssetsArchiveScope = "all-assets-provider-tables-v1"

type AssetsArchiveBinding struct {
	Source        AssetsSourceFingerprint `json:"source"`
	PlanSHA256    string                  `json:"first_plan_sha256"`
	OriginOwnerID string                  `json:"origin_owner_id"`
	Scope         string                  `json:"scope"`
	Tables        int                     `json:"tables"`
	Rows          int                     `json:"rows"`
}

// AssetsArchiveFact contains source-encoded immutable bytes. Table frames carry
// exact identifier/DDL bytes and closure; row frames retain SQLite typed cells.
// It is maintenance-only and must never be exposed by an application endpoint.
type AssetsArchiveFact struct {
	Kind       byte
	OwnerClass byte // K known account, U unknown account, G global, X unclassified
	Table      []byte
	KnownTable bool
	Rows       int
	Payload    []byte
}

func (p AssetsPlan) archiveBinding() AssetsArchiveBinding {
	return AssetsArchiveBinding{Source: p.state.source, PlanSHA256: p.state.summary.PlanSHA256, OriginOwnerID: p.state.owner, Scope: AssetsArchiveScope, Tables: len(p.state.snapshot.tables), Rows: p.state.snapshot.rows}
}

// WithArchiveBinding holds the live capability through a maintenance operation.
// The callback must not close the Snapshot or recursively enter plan methods.
func (p AssetsPlan) WithArchiveBinding(ctx context.Context, run func(AssetsArchiveBinding) error) error {
	if p.state == nil || p.state.snapshot == nil || run == nil {
		return assetsInvalid()
	}
	d := p.state.snapshot.disk
	d.mu.RLock()
	defer d.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.verify() != nil {
		return assetsInvalid()
	}
	if err := run(p.archiveBinding()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.verify() != nil {
		return assetsInvalid()
	}
	return nil
}

// VisitArchiveFacts streams ALL provider tables, including the migration ledger,
// global rows, foreign accounts and unknown future tables. Owner provenance is
// not filtering or authority. Cells reuse the original lossless reader; schema
// identifiers are byte arrays so invalid UTF-8 is never repaired by JSON.
func (p AssetsPlan) VisitArchiveFacts(ctx context.Context, visit func(AssetsArchiveFact) error) (binding AssetsArchiveBinding, err error) {
	if visit == nil {
		return binding, assetsInvalid()
	}
	err = p.WithArchiveBinding(ctx, func(b AssetsArchiveBinding) error {
		binding = b
		s := p.state.snapshot
		names := make([]string, 0, len(s.tables))
		for name := range s.tables {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			table := s.tables[name]
			columns := make([][]byte, len(table.Columns))
			for i, c := range table.Columns {
				columns[i] = []byte(c)
			}
			payload, e := json.Marshal(struct {
				Name    []byte   `json:"name"`
				DDL     []byte   `json:"ddl"`
				Columns [][]byte `json:"columns"`
				Known   bool     `json:"known"`
				Rows    int      `json:"rows"`
			}{[]byte(name), []byte(table.DDL), columns, table.Known, len(table.Rows)})
			if e != nil {
				return e
			}
			if e = visit(AssetsArchiveFact{Kind: 'T', Table: []byte(name), KnownTable: table.Known, Rows: len(table.Rows), Payload: payload}); e != nil {
				return e
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if s.disk.verify() != nil {
				return assetsInvalid()
			}
			e = s.eachFact(ctx, name, func(f assetsFact) error {
				if s.disk.verify() != nil {
					return assetsInvalid()
				}
				type cell struct {
					Name  []byte `json:"name"`
					Type  string `json:"type"`
					Value string `json:"value"`
				}
				cells := make([]cell, 0, len(table.Columns))
				for _, c := range table.Columns {
					v := f.Cells[c]
					cells = append(cells, cell{[]byte(c), v.Type, v.Value})
				}
				raw, e := json.Marshal(struct {
					RowID           *int64 `json:"rowid,omitempty"`
					Cells           []cell `json:"cells"`
					SourceRowSHA256 string `json:"source_row_sha256"`
				}{f.RowID, cells, f.SHA256})
				if e != nil {
					return e
				}
				class := byte('G')
				if c, exists := f.Cells["owner_user_id"]; exists && c.Type != "null" {
					owner := f.text("owner_user_id")
					class = 'X'
					if owner != "" && utf8.ValidString(owner) {
						class = 'U'
						if s.accounts[owner] {
							class = 'K'
						}
					}
				}
				if e = visit(AssetsArchiveFact{Kind: 'R', OwnerClass: class, Table: []byte(name), KnownTable: table.Known, Payload: raw}); e != nil {
					return e
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if s.disk.verify() != nil {
					return assetsInvalid()
				}
				return nil
			})
			if e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return AssetsArchiveBinding{}, err
	}
	return binding, nil
}
