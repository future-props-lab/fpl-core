// Package entityedit applies ID-based edits to detached JSON collections.
// Owners select collections and validate the resulting business document.
package entityedit

import (
	"encoding/json"
	"slices"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Item map[string]json.RawMessage
type Operation struct {
	Action   string  `json:"action"`
	ID       string  `json:"id"`
	ParentID *string `json:"parent_id"`
	Index    *int    `json:"index"`
	Value    Item    `json:"value"`
}

func Clone(items []Item) []Item {
	result := make([]Item, len(items))
	for index, item := range items {
		result[index] = Item{}
		for k, v := range item {
			result[index][k] = slices.Clone(v)
		}
	}
	return result
}
func ID(item Item) string { var id string; _ = json.Unmarshal(item["id"], &id); return id }
func Find(items []Item, id string) (int, error) {
	for index, item := range items {
		if ID(item) == id {
			return index, nil
		}
	}
	return -1, fault.New(404, "operation_target_not_found", "操作目标不存在")
}
func failure(detail string) error { return fault.New(422, "invalid_operation", detail) }
func Edit(original []Item, op Operation) ([]Item, error) {
	if op.ID == "" || utf8.RuneCountInString(op.ID) > 64 || (op.Index != nil && *op.Index < 0) {
		return nil, failure("操作标识或位置无效")
	}
	items := Clone(original)
	if op.Action == "insert" {
		if _, err := Find(items, op.ID); err == nil {
			return nil, fault.New(422, "duplicate_id", "不能创建重复 ID")
		}
		value := Clone([]Item{op.Value})[0]
		if _, ok := value["id"]; ok && ID(value) != op.ID {
			return nil, failure("value.id 必须与操作 id 一致")
		}
		value["id"], _ = json.Marshal(op.ID)
		index := len(items)
		if op.Index != nil {
			index = *op.Index
		}
		if index > len(items) {
			return nil, failure("插入位置超出范围")
		}
		return slices.Insert(items, index, value), nil
	}
	index, err := Find(items, op.ID)
	if err != nil {
		return nil, err
	}
	item := items[index]
	switch op.Action {
	case "update":
		if _, ok := op.Value["id"]; ok && ID(op.Value) != op.ID {
			return nil, failure("更新不能改变 ID")
		}
		for key, value := range op.Value {
			if _, ok := item[key]; !ok {
				return nil, failure("更新包含未知字段")
			}
			item[key] = slices.Clone(value)
		}
	case "remove":
		items = slices.Delete(items, index, index+1)
	case "move":
		if op.Index == nil || *op.Index >= len(items) {
			return nil, failure("移动位置超出范围")
		}
		items = slices.Delete(items, index, index+1)
		items = slices.Insert(items, *op.Index, item)
	case "duplicate":
		newID := ID(op.Value)
		if newID == "" {
			return nil, failure("复制必须提供未使用的 value.id")
		}
		if _, err := Find(items, newID); err == nil {
			return nil, failure("复制必须提供未使用的 value.id")
		}
		clone := Clone([]Item{item})[0]
		for k, v := range op.Value {
			clone[k] = slices.Clone(v)
		}
		target := len(items)
		if op.Index != nil {
			target = *op.Index
		}
		if target > len(items) {
			return nil, failure("复制位置超出范围")
		}
		items = slices.Insert(items, target, clone)
	default:
		return nil, failure("编辑操作无效")
	}
	return items, nil
}
