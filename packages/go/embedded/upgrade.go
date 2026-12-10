package embedded

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
)

// Upgrade changes only the established capability store during explicit stopped maintenance.
func (Provider) Upgrade(ctx context.Context, c apphost.EmbeddedConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w, err := read(c)
	if err != nil {
		return err
	}
	lock, err := lifecycle.Acquire(c.Root)
	if err != nil {
		return err
	}
	defer lock.Close()
	return codeagents.UpgradeConfiguration(c.Root, w.Instance)
}
