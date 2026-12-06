package apphost

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"os"
	"path/filepath"
)

type EmbeddedHistoryReceipt struct {
	State, AccountSHA256, ReceiptSHA256     string
	Conversations, Runs, Files, UnknownJobs int
}
type EmbeddedHistoryProvider interface {
	EmbeddedProvider
	MigrateHistory(context.Context, EmbeddedConfig, string) (EmbeddedHistoryReceipt, error)
}

func (d Definition) MigratePublicHistory(ctx context.Context, root, sourceCore string, port int) error {
	p, ok := d.Embedded.(EmbeddedHistoryProvider)
	if !ok || port < 1024 || port > 65535 || sourceCore == "" {
		return fmt.Errorf("需要明确的公共历史来源和嵌入入口")
	}
	owner, e := d.owned(root)
	if e != nil {
		return e
	}
	if !owner.Embedded {
		return fmt.Errorf("请先完成原账号嵌入交接，再补齐历史")
	}
	lock, e := lifecycle.Acquire(root)
	if e != nil {
		return e
	}
	defer lock.Close()
	if owner.Editors {
		raw, e := privatefile.Read(filepath.Join(root, "hub-lifecycle.json"), 4<<20)
		if e != nil || !completedEmbeddedSave(raw) {
			return fmt.Errorf("请先通过本工坊正常stop完成保存与任务核对")
		}
	}
	r, e := p.MigrateHistory(ctx, EmbeddedConfig{Root: filepath.Join(root, "core"), ApplicationID: d.ApplicationID, Origin: fmt.Sprintf("http://127.0.0.1:%d", port)}, sourceCore)
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}
