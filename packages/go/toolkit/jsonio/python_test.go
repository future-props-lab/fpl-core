package jsonio

import (
	"encoding/json"
	"testing"
)

func TestDistinctHistoricalPythonJSONEncodings(t *testing.T) {
	input := map[string]any{"text": "中😀\u2028", "numbers": []json.Number{"0.0", "1e-5"}}
	compact, err := PythonJSONCompact(input)
	if err != nil {
		t.Fatal(err)
	}
	if string(compact) != "{\"numbers\":[0.0,1e-05],\"text\":\"中😀\u2028\"}" {
		t.Fatalf("compact legacy JSON changed: %s", compact)
	}
	spaced, err := PythonJSON(input)
	if err != nil {
		t.Fatal(err)
	}
	if string(spaced) != "{\"numbers\": [0.0, 1e-05], \"text\": \"中😀\u2028\"}" {
		t.Fatalf("operation separators changed: %s", spaced)
	}
	ascii, err := PythonJSONASCII(input)
	if err != nil {
		t.Fatal(err)
	}
	if string(ascii) != `{"numbers": [0.0, 1e-05], "text": "\u4e2d\ud83d\ude00\u2028"}` {
		t.Fatalf("preview ASCII escaping changed: %s", ascii)
	}
}
