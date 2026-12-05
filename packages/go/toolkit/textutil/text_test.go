package textutil

import "testing"

func TestLegacyFullCasefoldAndWhitespace(t *testing.T) {
	for _, pair := range [][2]string{{"Straße", "STRASSE"}, {"Σςσ", "σσσ"}, {"ﬃ", "ffi"}} {
		if Fold(pair[0]) != Fold(pair[1]) {
			t.Fatal("full Unicode casefold mismatch")
		}
	}
	if Trim("\u001c\u3000 hello\u001f") != "hello" {
		t.Fatal("legacy whitespace changed")
	}
}

func TestFullLowercaseMappings(t *testing.T) {
	for _, pair := range [][2]string{{"Straße", "straße"}, {"İ", "i\u0307"}, {"ΟΣ", "ος"}, {"Σςσ", "σςσ"}} {
		if got := Lower(pair[0]); got != pair[1] {
			t.Fatalf("lower %q: %q", pair[0], got)
		}
	}
}
