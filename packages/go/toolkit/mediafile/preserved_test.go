package mediafile

import (
	"bytes"
	"context"
	"testing"
)

func TestPreservedSVGChecksOriginalTokensWithoutReserialization(t *testing.T) {
	good := []byte(`<svg width="8" height="9"><path d="M0 0h8" fill="red"/></svg>`)
	before := bytes.Clone(good)
	if _, e := ValidateOriginalReader(context.Background(), "old.svg", "image/svg+xml", bytes.NewReader(good), int64(len(good)), 1<<20); e == nil {
		t.Fatal("ordinary exact-byte policy changed")
	}
	got, e := ValidatePreservedOriginalReader(context.Background(), "old.svg", "image/svg+xml", bytes.NewReader(good), int64(len(good)), 1<<20)
	if e != nil || got.Bytes != int64(len(good)) || got.Kind != "image" || !bytes.Equal(good, before) {
		t.Fatal(got, e)
	}
	for _, bad := range []string{
		`<svg width="8" height="9"><script>alert(1)</script></svg>`,
		`<svg width="8" height="9"><path onclick="alert(1)"/></svg>`,
		`<svg width="8" height="9"><use href="https://example.test/a"/></svg>`,
		`<!DOCTYPE svg [<!ENTITY a "x">]><svg width="8" height="9"/>`,
		`<svg width="8" height="9"><path fill="url(https://example.test/a)" style="fill:red"/></svg>`,
		`<svg width="8" height="9"><path style="fill:url(https://example.test/a);fill:red"/></svg>`,
		`<svg width="8" height="9"><use id="loop" href="#loop"/></svg>`,
	} {
		if _, e := ValidatePreservedOriginalReader(context.Background(), "old.svg", "image/svg+xml", bytes.NewReader([]byte(bad)), int64(len(bad)), 1<<20); e == nil {
			t.Fatal("unsafe original accepted", bad)
		}
	}
}
