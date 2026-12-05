package entityedit

import (
	"encoding/json"
	"testing"
)

func raw(value string) json.RawMessage { return json.RawMessage(value) }
func TestDetachedIDEditsAndFailures(t *testing.T) {
	original := []Item{{"id": raw(`"a"`), "text": raw(`"original"`)}}
	changed, err := Edit(original, Operation{Action: "update", ID: "a", Value: Item{"text": raw(`"changed"`)}})
	if err != nil {
		t.Fatal(err)
	}
	if string(original[0]["text"]) != `"original"` || string(changed[0]["text"]) != `"changed"` {
		t.Fatal("edit mutated original")
	}
	if _, err := Edit(original, Operation{Action: "update", ID: "a", Value: Item{"id": raw(`"different"`)}}); err == nil {
		t.Fatal("identity changed")
	}
	if _, err := Edit(original, Operation{Action: "update", ID: "a", Value: Item{"unknown": raw(`true`)}}); err == nil {
		t.Fatal("unknown field accepted")
	}
	items, err := Edit(original, Operation{Action: "duplicate", ID: "a", Value: Item{"id": raw(`"b"`)}})
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	items, err = Edit(items, Operation{Action: "move", ID: "b", Index: &zero})
	if err != nil || ID(items[0]) != "b" {
		t.Fatal("stable move", err)
	}
	items, err = Edit(items, Operation{Action: "remove", ID: "a"})
	if err != nil || len(items) != 1 || ID(items[0]) != "b" {
		t.Fatal("stable remove", err)
	}
	if _, err := Edit(items, Operation{Action: "insert", ID: "b", Value: Item{}}); err == nil {
		t.Fatal("duplicate ID accepted")
	}
}
