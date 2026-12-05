package catalog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// WritePrivate freezes a planned artifact for a future authenticated importer.
// It neither creates an account nor marks one ready. The path must be new inside
// an existing private directory. Only target-encrypted credentials are written.
// Callers retain the Summary.PlanSHA256 alongside this private artifact.
func (p *LegacyImportPlan) WritePrivate(ctx context.Context, path string) error {
	if p == nil || legacyHash(p.payload) != p.summary.PlanSHA256 {
		return fmt.Errorf("目录迁入计划不可用")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if _, err := privatefile.CheckRoot(dir); err != nil {
		return fmt.Errorf("计划目录必须已存在且仅账号本人可访问")
	}
	temporary, err := os.CreateTemp(dir, ".catalog-plan-")
	if err != nil {
		return fmt.Errorf("无法准备私有目录计划")
	}
	name := temporary.Name()
	defer os.Remove(name)
	defer temporary.Close()
	if err := temporary.Chmod(0600); err != nil {
		return fmt.Errorf("计划权限未确认")
	}
	if _, err := temporary.Write(p.payload); err != nil {
		return fmt.Errorf("计划写入未确认")
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("计划持久化未确认")
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("计划关闭未确认")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A hard link publishes this newly owned private temporary file without
	// replacing an existing plan; it never links to a source database or asset.
	if err := os.Link(name, path); err != nil {
		return fmt.Errorf("计划目标已存在或无法独占发布；未覆盖原件")
	}
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("计划已发布，目录持久化未确认")
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("计划已发布，目录持久化未确认")
	}
	return nil
}
