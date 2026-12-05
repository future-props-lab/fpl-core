package toolapi

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"reflect"
	"testing"
)

//go:embed source-templates.json
var sourceTemplates []byte

func TestSourceTemplateOutcomes(t *testing.T) {
	var rows []struct {
		Label    string
		Template any
		Input    map[string]any
		Value    any
		Error    string
	}
	decoder := json.NewDecoder(bytes.NewReader(sourceTemplates))
	decoder.UseNumber()
	if err := decoder.Decode(&rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		t.Run(row.Label, func(t *testing.T) {
			value, err := Render(row.Template, row.Input)
			if row.Error != "" {
				if err == nil || err.Error() != row.Error {
					t.Fatalf("err=%v want=%s", err, row.Error)
				}
			} else if err != nil || !reflect.DeepEqual(value, row.Value) {
				t.Fatalf("value=%#v want=%#v err=%v", value, row.Value, err)
			}
		})
	}
}
