package jsonio

import (
	"encoding/json"
	"testing"
)

func TestRevisionIntegersDoNotRoundThroughFloat64(t *testing.T) {
	for text, wanted := range map[string]int64{"1.0": 1, "1e0": 1, "9.007199254740993e15": 9007199254740993, "9223372036854775807": 9223372036854775807, "-9223372036854775808.0": -9223372036854775808} {
		var value Integer64
		if err := json.Unmarshal([]byte(text), &value); err != nil || int64(value) != wanted {
			t.Fatal(text, value, err)
		}
	}
	for _, text := range []string{`"1"`, "true", "null", "1.01", "9223372036854775808", "-9223372036854775809", "1e999999999", "0x10", "1/1"} {
		var value Integer64
		if err := json.Unmarshal([]byte(text), &value); err == nil {
			t.Fatal("invalid integer accepted", text)
		}
	}
}
