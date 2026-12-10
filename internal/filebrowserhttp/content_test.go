package filebrowserhttp

import (
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestActiveDocumentTypesDownloadAndSafeMediaRemainInline(t *testing.T) {
	for _, item := range []struct {
		mime     string
		download bool
		expected string
	}{{"image/png", false, "inline"}, {"image/svg+xml", false, "attachment"}, {"text/html", false, "attachment"}, {"video/mp4", true, "attachment"}} {
		w := httptest.NewRecorder()
		PrepareContent(w, protocol.LibraryEntry{Resource: protocol.Resource{MIMEType: item.mime, Name: "测试文件"}}, item.download)
		if !strings.HasPrefix(w.Header().Get("Content-Disposition"), item.expected) || w.Header().Get("Content-Security-Policy") != "sandbox" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal(item, w.Header())
		}
		if item.expected == "attachment" && item.mime != "video/mp4" && w.Header().Get("Content-Type") != "application/octet-stream" {
			t.Fatal(item, w.Header())
		}
	}
}
