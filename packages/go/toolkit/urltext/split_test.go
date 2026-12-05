package urltext

import "testing"

func TestStoredLinksPreservePercentTextAndUnparsedPorts(t *testing.T) {
	for value, wanted := range map[string]Parts{"HTTPS://ExAmple.invalid:bad/%zz": {Scheme: "https", Hostname: "example.invalid"}, "http:opaque": {Scheme: "http"}, "mailto:test@example.invalid": {Scheme: "mailto"}, " http://[fe80::1%tESt]:bad/path": {Scheme: "http", Hostname: "fe80::1%tESt"}, "https://[vF.future]/": {Scheme: "https", Hostname: "vf.future"}} {
		actual, err := Split(value)
		if err != nil || actual != wanted {
			t.Fatal("stored link changed", actual, wanted, err)
		}
	}
	for _, value := range []string{"http://[not-ip]", "http://x[::1]/", "http://[127.0.0.1]/", "http://[::1]extra/", "http://example℀.invalid/"} {
		if _, err := Split(value); err == nil {
			t.Fatal("invalid textual authority accepted")
		}
	}
}
