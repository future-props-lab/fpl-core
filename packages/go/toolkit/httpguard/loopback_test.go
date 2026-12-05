package httpguard

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExactOriginBoundary(t *testing.T) {
	for _, raw := range []string{"http://localhost:1234", "http://127.0.0.1:01234", "http://127.0.0.1:1234/", "http://127.0.0.1:0", "http://127.0.0.1:1234?x=1", "https://127.0.0.1:1234"} {
		if _, err := Origin(raw); err == nil {
			t.Fatal("noncanonical origin accepted", raw)
		}
	}
	const origin = "http://127.0.0.1:1234"
	h, err := Boundary(origin, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		url, method, origin, site string
		status                    int
	}{
		{origin, "GET", "", "", 204},
		{"http://other.invalid:1234", "GET", "", "", 403},
		{origin, "POST", "http://127.0.0.1:3456", "", 403},
		{origin, "GET", "", "cross-site", 403},
		{origin, "POST", origin, "same-origin", 204},
	} {
		r := httptest.NewRequest(test.method, test.url, nil)
		r.Header.Set("Origin", test.origin)
		r.Header.Set("Sec-Fetch-Site", test.site)
		r.Header.Set("X-Forwarded-Host", "127.0.0.1:1234")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatal("incorrect origin boundary", w.Code, test.status)
		}
	}
}
