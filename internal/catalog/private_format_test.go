package catalog

import (
	"fmt"
	"testing"
)

func TestPrivateCatalogFormattingNeverTraversesRowsOrPlanBytes(t *testing.T) {
	values := []struct {
		value any
		want  string
	}{
		{SourceSnapshot{providers: []legacyProvider{{Name: "private-name", Ciphertext: "synthetic-private-source-cipher"}}}, "private Models catalog snapshot"},
		{&LegacyImportPlan{payload: []byte("synthetic-private-target-cipher"), document: []byte("private account configuration")}, "private planned Models catalog import"},
	}
	for _, item := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
			if got := fmt.Sprintf(verb, item.value); got != item.want {
				t.Fatalf("private value traversed by %s", verb)
			}
		}
	}
}
