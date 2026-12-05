// Package httpendpoint defines the shared owner-configured HTTP address policy.
// Local services are supported; authorization belongs to the calling use case.
package httpendpoint

import (
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

func Normalize(value string) (string, error) {
	value = textutil.Trim(value)
	bad := func() (string, error) { return "", fmt.Errorf("仅支持不含凭据的 HTTP(S) 服务地址") }
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.Contains(value, "\\") || u.Port() == "0" {
		return bad()
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return bad()
		}
	}
	for _, r := range value {
		if r < 33 {
			return bad()
		}
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()) {
		return bad()
	}
	return value, nil
}
