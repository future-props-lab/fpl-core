package assetapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
)

func TestPreviewReadsOnlyAuthorizedTextPrefix(t *testing.T) {
	h := thumbnailFixture(t, nil)
	raw := strings.Repeat("界", 21846) + "not part of the preview"
	upload := func(owner string) string {
		f, err := h.files.UploadLibrary(context.Background(), owner, assets.Upload{RequestID: "preview", Filename: "说明.MD", MIME: "text/markdown", Data: []byte(raw), MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		return "/v1/files/" + f.ID + "/preview"
	}
	path := upload("owner")
	before := h.authority.checks
	w := h.call(http.MethodGet, path, "")
	var out struct {
		Kind, Text string
		Truncated  bool
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Kind != "text" || !out.Truncated || out.Text != strings.Repeat("界", 21845) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("text preview mismatch: HTTP %d, kind %q, bytes %d, truncated %v", w.Code, out.Kind, len(out.Text), out.Truncated)
	}
	if h.authority.checks-before < 3 {
		t.Fatal("no final authorization check")
	}
	h.authority.revokeAt = h.authority.checks + (h.authority.checks - before)
	if w = h.call(http.MethodGet, path, ""); w.Code != 401 || strings.Contains(w.Body.String(), "界") {
		t.Fatalf("late session revocation returned %d", w.Code)
	}
	h.authority.revokeAt = 0
	if w = h.call(http.MethodGet, upload("other"), ""); w.Code != 404 || strings.Contains(w.Body.String(), "界") {
		t.Fatalf("foreign preview returned %d", w.Code)
	}
	h.authority.revoked = true
	if w = h.call(http.MethodGet, path, ""); w.Code != 401 || strings.Contains(w.Body.String(), "界") {
		t.Fatalf("revoked preview returned %d", w.Code)
	}
}

func TestPreviewUnderstandsTextBOMAndNeverClaimsAPDFRenderer(t *testing.T) {
	h := thumbnailFixture(t, nil)
	for _, tc := range []struct{ name, mime, content, kind, text string }{
		{"list.csv", "text/csv", "\ufeff甲,乙\n", "text", "甲,乙\n"},
		{"notes.txt", "text/plain", strings.Repeat("a", 64<<10), "text", strings.Repeat("a", 64<<10)},
		{"data.json", "application/json", "{\"value\":\"<abc>\"}", "text", "{\"value\":\"<abc>\"}"},
		{"sample.pdf", "application/pdf", "%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF", "unsupported", ""},
	} {
		f, err := h.files.UploadLibrary(context.Background(), "owner", assets.Upload{RequestID: tc.kind + strings.Split(tc.name, ".")[0], Filename: tc.name, MIME: tc.mime, Data: []byte(tc.content), MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(tc.name, err)
		}
		w := h.call(http.MethodGet, "/v1/files/"+f.ID+"/preview", "")
		var out struct {
			Kind, Text string
			Truncated  bool
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Kind != tc.kind || out.Text != tc.text || out.Truncated {
			t.Fatalf("unexpected %s preview: HTTP %d kind %q", tc.name, w.Code, out.Kind)
		}
	}
}

func TestPreviewDecodesLegacyTextWithoutSplittingUTF8(t *testing.T) {
	for _, tc := range []struct {
		raw, want string
		cut       bool
	}{
		{"\xff\xfe\x2d\x4e", "中", false}, {"\xfe\xff\x4e\x2d", "中", false}, {"\xd6\xd0\xce\xc4", "中文", false},
		{"片段\xf0\x9f", "片段", true}, {"片段🙂", "片段🙂", true},
		{"\xff\xfe\x2d\x4e\x3d\xd8", "中", true},
		{"\xd6\xd0\xce", "中", true}, {"\xd6\xd0\x81\x30\x81", "中", true},
	} {
		got, err := decodePreview([]byte(tc.raw), tc.cut)
		if err != nil || got != tc.want {
			t.Errorf("want %q, got %q, error %v", tc.want, got, err)
		}
	}
}
