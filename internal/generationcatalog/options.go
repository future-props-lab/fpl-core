// Package generationcatalog embeds the maintained native provider's pure
// parameter declarations. Account-specific selections belong to catalog.
package generationcatalog

import (
	_ "embed"
	"encoding/json"
	"sync"

	"github.com/future-props-lab/fpl-core/protocol"
)

//go:embed options.json
var source []byte
var templates = sync.OnceValues(func() (map[string]map[string][]json.RawMessage, error) {
	var document struct {
		Templates map[string]map[string][]json.RawMessage
	}
	err := json.Unmarshal(source, &document)
	return document.Templates, err
})

// Template returns an independent value, so callers cannot mutate later
// accounts' declarations. The Boolean is only the explicit upload setting.
func Template(kind, slug string, uploadConfigured bool) (protocol.GenerationOption, bool, error) {
	var result protocol.GenerationOption
	all, err := templates()
	if err != nil {
		return result, false, err
	}
	values := all[kind][slug]
	if len(values) != 2 {
		return result, false, nil
	}
	index := 0
	if uploadConfigured {
		index = 1
	}
	if err = json.Unmarshal(values[index], &result); err != nil {
		return result, false, err
	}
	return result, true, nil
}
