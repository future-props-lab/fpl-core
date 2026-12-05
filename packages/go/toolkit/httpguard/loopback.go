// Package httpguard provides the shared local-service HTTP boundary.
package httpguard

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func Origin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("服务需要明确的本机回环 HTTP 来源")
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil || p < 1 || p > 65535 || raw != "http://127.0.0.1:"+strconv.Itoa(p) {
		return nil, fmt.Errorf("本机服务端口无效")
	}
	return u, nil
}
func Boundary(origin string, next http.Handler) (http.Handler, error) {
	u, err := Origin(origin)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.Host != u.Host {
			fault.Write(w, fault.New(403, "invalid_host", "服务来源无效"))
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			fault.Write(w, fault.New(403, "invalid_origin", "请求来源无效"))
			return
		}
		if r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin {
			fault.Write(w, fault.New(403, "invalid_origin", "请求来源无效"))
			return
		}
		next.ServeHTTP(w, r)
	}), nil
}
