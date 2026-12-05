package providerresult

import (
	"io"
	"strings"
	"testing"
)

func TestInlineAggregateBudgetCountsUnescapedEncoding(t *testing.T) {
	for _, extra := range []int{0, 1} {
		p := &inlineJSON{media: (700 << 20) - 4}
		reader := &inlineBudgetReader{input: strings.NewReader("data:video/mp4;base64," + strings.Repeat("A", 4+extra)), parser: p, header: true}
		_, e := io.Copy(io.Discard, reader)
		if extra == 0 && (e != nil || p.media != 700<<20) {
			t.Fatal("exact aggregate encoding limit rejected")
		}
		if extra == 1 && e == nil {
			t.Fatal("aggregate overflow accepted")
		}
		if p.metadata != int64(len("data:video/mp4;base64,")) {
			t.Fatal("header counted as media")
		}
	}
}
