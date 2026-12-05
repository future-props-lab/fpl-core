package catalog

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (c Catalog) SetDefaults(ctx context.Context, defaults map[string]string, expected *int64) (View, error) {
	if expected == nil || *expected < 0 || defaults == nil {
		return View{}, fault.New(422, "validation", "需要默认模型与目录修订版本")
	}
	saved, _, err := c.Saved(ctx)
	if err != nil {
		return View{}, err
	}
	saved.Defaults = defaults
	return c.Save(ctx, saved, *expected, "", nil)
}
