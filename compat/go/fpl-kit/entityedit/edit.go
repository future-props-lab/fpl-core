// Package entityedit preserves the original fpl-kit import path.
package entityedit

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/entityedit"
)

type Item = toolkit.Item
type Operation = toolkit.Operation

func Clone(items []Item) []Item {
	return toolkit.Clone(items)
}

func ID(item Item) string {
	return toolkit.ID(item)
}

func Find(items []Item, id string) (int, error) {
	return toolkit.Find(items, id)
}

func Edit(original []Item, op Operation) ([]Item, error) {
	return toolkit.Edit(original, op)
}
