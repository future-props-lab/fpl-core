package contract

import (
	"strings"
	"sync"
	"testing"
)

func TestWireAliasesAndConditionalOmissionPreserveFreeJSONAndRequiredValidation(t *testing.T) {
	bundle, err := New([]byte(`{"$defs":{"Root":{"type":"object","additionalProperties":false,"x-fpl-field-names":{"entry_id":"entryId"},"properties":{"entryId":{"type":"string"},"items":{"type":"array","items":{"oneOf":[{"$ref":"#/$defs/Text"},{"$ref":"#/$defs/Other"}]}},"settings":{"type":"object","default":{},"x-fpl-exclude-falsy":true},"free":{"type":"object","additionalProperties":true}},"required":["entryId","items","free"]},"Text":{"type":"object","additionalProperties":false,"properties":{"type":{"const":"text"},"note":{"anyOf":[{"type":"string"},{"type":"null"}],"x-fpl-exclude-null":true},"value":{"type":"string","default":""}},"required":["type","note"]},"Other":{"type":"object","additionalProperties":false,"properties":{"type":{"const":"other"},"count":{"type":"integer","default":0}},"required":["type"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"entry_id":"main","items":[{"type":"text","note":null},{"type":"other"}],"free":{"preserve":null,"number":9007199254740993}}`)
	expected := `{"entryId":"main","free":{"number":9007199254740993,"preserve":null},"items":[{"type":"text","value":""},{"count":0,"type":"other"}]}`
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			result, err := bundle.Project("Root", raw)
			if err != nil || string(result) != expected {
				t.Error("wire projection", string(result), err)
			}
		})
	}
	group.Wait()
	if strings.Contains(string(raw), `"entryId"`) {
		t.Fatal("caller document changed")
	}
	for _, invalid := range []string{
		`{"entryId":"main","entry_id":"other","items":[],"free":{}}`,
		`{"entryId":"main","items":[{"type":"text"}],"free":{}}`,
		`{"entryId":"main","items":[{"type":"text","note":false}],"free":{}}`,
	} {
		if _, err := bundle.Project("Root", []byte(invalid)); err == nil {
			t.Fatal("projection bypassed input validation")
		}
	}
}

func TestIgnoredAliasDuplicatesUseWireFieldAndFalseyRulesAreExplicit(t *testing.T) {
	bundle, err := New([]byte(`{"$defs":{"View":{"type":"object","x-fpl-extra":"ignore","x-fpl-field-names":{"display_name":"displayName"},"properties":{"displayName":{"type":"string"},"optional":{"default":null,"x-fpl-exclude-falsy":true}},"required":["displayName"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{`null`, `false`, `0`, `-0.0`, `0e4`, `""`, `[]`, `{}`} {
		raw := `{"displayName":"wire","display_name":"ignored","optional":` + value + `}`
		result, err := bundle.Project("View", []byte(raw))
		if err != nil || string(result) != `{"displayName":"wire"}` {
			t.Fatal("falsey projection", value, string(result), err)
		}
	}
	for _, value := range []string{`1`, `"0"`, `[null]`, `{"keep":null}`} {
		result, err := bundle.Project("View", []byte(`{"displayName":"wire","optional":`+value+`}`))
		if err != nil || !strings.Contains(string(result), `"optional"`) {
			t.Fatal("truthy value dropped", value, err)
		}
	}
}

func TestNonNullProjectionOnlyOmitsDeclaredFieldsAndIsPerCall(t *testing.T) {
	bundle, err := New([]byte(`{"$defs":{"Model":{"type":"object","properties":{"nullable":{"type":["string","null"]},"free":{"type":"object","additionalProperties":true},"children":{"type":"array","items":{"$ref":"#/$defs/Model"}}},"required":["nullable","free"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"nullable":null,"free":{"keep":null},"children":[{"nullable":null,"free":{"keep":null}}]}`)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			nonNull, err := bundle.ProjectNonNull("Model", raw)
			if err != nil || string(nonNull) != `{"children":[{"free":{"keep":null}}],"free":{"keep":null}}` {
				t.Error("model/free dictionary null semantics", string(nonNull), err)
			}
			ordinary, err := bundle.Project("Model", raw)
			if err != nil || !strings.Contains(string(ordinary), `"nullable":null`) {
				t.Error("projection mode leaked to other caller", string(ordinary), err)
			}
		})
	}
	wg.Wait()
	if _, err := bundle.ProjectNonNull("Model", []byte(`{"free":{}}`)); err == nil {
		t.Fatal("omission skipped required input validation")
	}
}
