package assistant

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestOriginalPydanticDefaultsAndWireProjection(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-contracts.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name            string
		Input, Expected json.RawMessage
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := contracts().Project(tc.Name, tc.Input)
			if err != nil {
				t.Fatal(err)
			}
			var a, b any
			json.Unmarshal(got, &a)
			json.Unmarshal(tc.Expected, &b)
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("got %s; wanted %s", got, tc.Expected)
			}
		})
	}
}
