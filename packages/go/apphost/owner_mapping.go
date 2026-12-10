package apphost

import (
	"context"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type directoryAuthority interface {
	Directory(context.Context, string, []string, []string) (client.Directory, error)
}

// A migration alias cannot name another live or inactive canonical account.
// Otherwise an unmapped account and a mapped account could share one business
// owner even though the configured alias map itself contains no duplicates.
func verifyOwnerMapping(ctx context.Context, authority Authority, canonical, owner string) error {
	if canonical == owner {
		return nil
	}
	directory, ok := authority.(directoryAuthority)
	if !ok {
		return fault.New(503, "owner_mapping_unverified", "账号迁移映射无法核验")
	}
	result, err := directory.Directory(ctx, canonical, []string{owner}, nil)
	if err != nil {
		return upstream(err)
	}
	if result.Caller.ID != canonical || !result.Caller.Active {
		return fault.New(401, "unauthorized", "Core 应用会话已失效")
	}
	for _, profile := range result.Profiles {
		if profile.ID == owner {
			return fault.New(409, "owner_mapping_conflict", "账号迁移映射与已有账号冲突，不能共享业务数据")
		}
	}
	return nil
}
