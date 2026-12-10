package protocol

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"strconv"
)

// ParseAssistantRevision is shared by the two finite HTTP adapters. The list
// retains query multiplicity so duplicate revisions are not silently selected.
func ParseAssistantRevision(values []string) (*int64, error) {
	if len(values) != 1 {
		return nil, fault.New(422, "validation", "需要唯一的对话修订版本")
	}
	n, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil || n < 0 {
		return nil, fault.New(422, "validation", "对话修订版本无效")
	}
	return &n, nil
}
