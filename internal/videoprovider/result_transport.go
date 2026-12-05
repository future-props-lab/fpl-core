package videoprovider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/idna"
)

// ResultRoundTripper is a deliberately sealed capability: a generic transport
// can silently re-resolve a checked hostname, defeating DNS pinning. Construct
// this capability with NewResultTransport; no ambient proxy or credentials are
// inherited. Internal test-only fields allow real TLS httptest without opening
// a runtime loopback-result exception.
type ResultRoundTripper interface {
	http.RoundTripper
	resultDownloadTransport()
}
type ResultTransport struct {
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
	roots  *x509.CertPool
}

func NewResultTransport() *ResultTransport {
	return &ResultTransport{
		lookup: net.DefaultResolver.LookupNetIP,
		dial:   (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
	}
}
func (*ResultTransport) resultDownloadTransport() {}
func (*ResultTransport) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "videoprovider.ResultTransport(controlled)")
}
func (*ResultTransport) MarshalJSON() ([]byte, error) { return nil, downloadFault("private_transport") }

type resultAuthorizationKey struct{}

func resultAuthorized(ctx context.Context) error {
	fn, _ := ctx.Value(resultAuthorizationKey{}).(func(context.Context) error)
	if fn == nil {
		return downloadFault("authorization_unavailable")
	}
	e := fn(ctx)
	if e != nil {
		return downloadFault("authorization_revoked")
	}
	if ctx.Err() != nil {
		return downloadFault("download_cancelled")
	}
	return nil
}

func (t *ResultTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t == nil || t.lookup == nil || t.dial == nil || r.Method != http.MethodGet || r.Body != nil || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Proxy-Authorization") != "" {
		return nil, downloadFault("invalid_result_transport")
	}
	if e := resultAuthorized(r.Context()); e != nil {
		return nil, e
	}
	u, port, e := resultURL(r.URL.String())
	if e != nil {
		return nil, e
	}
	addresses, e := t.addresses(r.Context(), u.Hostname())
	if e != nil {
		return nil, e
	}
	if e = resultAuthorized(r.Context()); e != nil {
		return nil, e
	}
	return t.pinnedRoundTrip(r, addresses[0], port, 15*time.Second)
}

// URL remains the original hostname. Only the TCP destination is replaced, so
// net/http continues to verify TLS and use SNI for the original hostname.
func (t *ResultTransport) pinnedRoundTrip(r *http.Request, ip netip.Addr, port string, timeout time.Duration) (*http.Response, error) {
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 64 << 10, TLSHandshakeTimeout: timeout, ResponseHeaderTimeout: 120 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: t.roots}, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		if e := resultAuthorized(ctx); e != nil {
			return nil, e
		}
		dialCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		connection, e := t.dial(dialCtx, network, net.JoinHostPort(ip.String(), port))
		if e != nil {
			return nil, e
		}
		return &resultDeadlineConn{Conn: connection}, nil
	}}
	response, e := tr.RoundTrip(r)
	if e != nil {
		tr.CloseIdleConnections()
		return nil, e
	}
	response.Body = &resultBody{ReadCloser: response.Body, closeTransport: tr.CloseIdleConnections}
	return response, nil
}

// Source httpx read/write timeouts are per I/O operation, not a total transfer
// deadline: a large valid result may take more than 120 seconds overall.
type resultDeadlineConn struct{ net.Conn }

func (c *resultDeadlineConn) Read(p []byte) (int, error) {
	if e := c.Conn.SetReadDeadline(time.Now().Add(120 * time.Second)); e != nil {
		return 0, e
	}
	return c.Conn.Read(p)
}
func (c *resultDeadlineConn) Write(p []byte) (int, error) {
	if e := c.Conn.SetWriteDeadline(time.Now().Add(120 * time.Second)); e != nil {
		return 0, e
	}
	return c.Conn.Write(p)
}

type resultBody struct {
	io.ReadCloser
	closeTransport func()
}

func (b *resultBody) Close() error { e := b.ReadCloser.Close(); b.closeTransport(); return e }
func resultURL(raw string) (*url.URL, string, error) {
	if len(raw) == 0 || len(raw) > 16384 {
		return nil, "", downloadFault("invalid_result_url")
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, "", downloadFault("invalid_result_url")
	}
	hostname := u.Hostname()
	if _, parseErr := netip.ParseAddr(hostname); parseErr != nil {
		hostname, e = idna.Lookup.ToASCII(hostname)
		if e != nil || hostname == "" {
			return nil, "", downloadFault("invalid_result_url")
		}
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	p, e := strconv.Atoi(port)
	if e != nil || p < 1 || p > 65535 {
		return nil, "", downloadFault("invalid_result_url")
	}
	if u.Port() != "" {
		u.Host = net.JoinHostPort(hostname, port)
	} else if strings.Contains(hostname, ":") {
		u.Host = "[" + hostname + "]"
	} else {
		u.Host = hostname
	}
	return u, port, nil
}
func (t *ResultTransport) addresses(ctx context.Context, hostname string) ([]netip.Addr, error) {
	if ip, e := netip.ParseAddr(hostname); e == nil {
		if !publicResultIP(ip) {
			return nil, downloadFault("nonpublic_result_address")
		}
		return []netip.Addr{ip}, nil
	}
	if e := resultAuthorized(ctx); e != nil {
		return nil, e
	}
	addresses, e := t.lookup(ctx, "ip", hostname)
	if e != nil {
		return nil, downloadFault("result_dns_unavailable")
	}
	if len(addresses) == 0 || len(addresses) > 256 {
		return nil, downloadFault("invalid_result_dns")
	}
	synthetic := false
	for _, ip := range addresses {
		if !ip.IsValid() || ip.Zone() != "" {
			return nil, downloadFault("invalid_result_dns")
		}
		synthetic = synthetic || syntheticResultIP(ip)
	}
	if synthetic {
		local := strings.ToLower(strings.TrimSuffix(hostname, "."))
		if !strings.Contains(local, ".") || strings.HasSuffix(local, ".local") || strings.HasSuffix(local, ".localhost") || strings.HasSuffix(local, ".internal") || strings.HasSuffix(local, ".home.arpa") {
			return nil, downloadFault("nonpublic_result_address")
		}
		for _, ip := range addresses {
			if !publicResultIP(ip) && !syntheticResultIP(ip) {
				return nil, downloadFault("nonpublic_result_address")
			}
		}
		addresses, e = t.publicDNS(ctx, hostname)
		if e != nil {
			return nil, e
		}
	}
	for _, ip := range addresses {
		if !publicResultIP(ip) {
			return nil, downloadFault("nonpublic_result_address")
		}
	}
	// Source prefers IPv4 and keeps same-family resolver order.
	sort.SliceStable(addresses, func(i, j int) bool { return addresses[i].Is4() && !addresses[j].Is4() })
	return addresses, nil
}
func (t *ResultTransport) publicDNS(ctx context.Context, hostname string) ([]netip.Addr, error) {
	result := []netip.Addr{}
	seen := map[netip.Addr]bool{}
	for _, record := range []struct {
		name string
		code int
	}{{"A", 1}, {"AAAA", 28}} {
		if e := resultAuthorized(ctx); e != nil {
			return nil, e
		}
		query := url.Values{"name": {hostname}, "type": {record.name}}
		queryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		request, e := http.NewRequestWithContext(queryCtx, http.MethodGet, "https://1.1.1.1/dns-query?"+query.Encode(), nil)
		if e != nil {
			cancel()
			return nil, downloadFault("public_dns_unavailable")
		}
		request.Header.Set("Accept", "application/dns-json")
		response, e := t.pinnedRoundTrip(request, netip.MustParseAddr("1.1.1.1"), "443", 4*time.Second)
		if e != nil {
			cancel()
			return nil, downloadFault("public_dns_unavailable")
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
		closeErr := response.Body.Close()
		authErr := resultAuthorized(queryCtx)
		cancel()
		if authErr != nil {
			return nil, authErr
		}
		if readErr != nil || closeErr != nil || response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, downloadFault("public_dns_unavailable")
		}
		body, e := decodeObject(raw, 64<<10)
		if e != nil || body["Status"] != json.Number("0") {
			return nil, downloadFault("invalid_public_dns")
		}
		answers := []any{}
		if v, exists := body["Answer"]; exists {
			var ok bool
			answers, ok = v.([]any)
			if !ok {
				return nil, downloadFault("invalid_public_dns")
			}
		}
		for _, v := range answers {
			answer := object(v)
			if answer["type"] != json.Number(strconv.Itoa(record.code)) {
				continue
			}
			ip, e := netip.ParseAddr(textValue(answer["data"]))
			if e != nil || !publicResultIP(ip) {
				return nil, downloadFault("invalid_public_dns")
			}
			if !seen[ip] {
				seen[ip] = true
				result = append(result, ip)
			}
			if len(result) > 256 {
				return nil, downloadFault("invalid_public_dns")
			}
		}
	}
	if len(result) == 0 {
		return nil, downloadFault("invalid_public_dns")
	}
	return result, nil
}

func prefixes(values ...string) []netip.Prefix {
	p := make([]netip.Prefix, len(values))
	for i, s := range values {
		p[i] = netip.MustParsePrefix(s)
	}
	return p
}
func inPrefixes(ip netip.Addr, ranges []netip.Prefix) bool {
	for _, p := range ranges {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// The source uses Python 3.13 ipaddress.is_global && !is_multicast. Keep its
// public exceptions, mapped-v4 behavior, CGNAT exclusion and documentation nets.
var resultPrivate4 = prefixes("0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "100.64.0.0/10")
var resultPrivate6 = prefixes("::1/128", "::/128", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "fc00::/7", "fe80::/10")
var resultExceptions6 = prefixes("2001:1::1/128", "2001:1::2/128", "2001:3::/32", "2001:4:112::/48", "2001:20::/28", "2001:30::/28")
var resultSynthetic = prefixes("198.18.0.0/15", "2001:2::/48")

func publicResultIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" || ip.IsMulticast() {
		return false
	}
	ip = ip.Unmap()
	if ip.IsMulticast() {
		return false
	}
	if ip.Is4() {
		return ip == netip.MustParseAddr("192.0.0.9") || ip == netip.MustParseAddr("192.0.0.10") || !inPrefixes(ip, resultPrivate4)
	}
	return inPrefixes(ip, resultExceptions6) || !inPrefixes(ip, resultPrivate6)
}
func syntheticResultIP(ip netip.Addr) bool { return inPrefixes(ip, resultSynthetic) }
