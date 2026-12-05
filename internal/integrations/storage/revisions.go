package storage

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func checkIntegrationRevision(current map[string]any, expected int64, advance bool) error {
	revision, ok := current["revision"].(int64)
	if !ok {
		return fault.New(503, "integration_corrupt", "集成修订不可读")
	}
	if revision != expected || (advance && revision == int64(^uint64(0)>>1)) {
		raw, _ := json.Marshal(current)
		return &fault.Error{Status: 409, Code: "revision_conflict", Detail: "配置已发生变化，请核对后重试", Current: raw}
	}
	return nil
}
