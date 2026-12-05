// Package urltext preserves the lexical behavior of stored links. It performs
// no network access and does not validate a destination for HTTP execution.
package urltext

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type Parts struct{ Scheme, Hostname string }

var futureIP = regexp.MustCompile(`^[vV][a-fA-F0-9]+\..+$`)

func alpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func Split(value string) (Parts, error) {
	var result Parts
	invalid := errors.New("文字链接格式无效")
	value = strings.TrimLeftFunc(value, func(r rune) bool { return r <= 32 })
	value = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(value)
	if colon := strings.IndexByte(value, ':'); colon > 0 && alpha(value[0]) {
		valid := true
		for _, c := range []byte(value[:colon]) {
			if !alpha(c) && !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.' {
				valid = false
				break
			}
		}
		if valid {
			result.Scheme = strings.ToLower(value[:colon])
			value = value[colon+1:]
		}
	}
	if !strings.HasPrefix(value, "//") {
		return result, nil
	}
	netloc := value[2:]
	if end := strings.IndexAny(netloc, "/?#"); end >= 0 {
		netloc = netloc[:end]
	}
	opening, closing := strings.Contains(netloc, "["), strings.Contains(netloc, "]")
	if opening != closing {
		return result, invalid
	}
	hostinfo := netloc
	if at := strings.LastIndexByte(hostinfo, '@'); at >= 0 {
		hostinfo = hostinfo[at+1:]
	}
	host := hostinfo
	if opening && closing {
		if start := strings.IndexByte(hostinfo, '['); start >= 0 {
			if start != 0 {
				return result, invalid
			}
			rest := hostinfo[1:]
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return result, invalid
			}
			host = rest[:end]
			port := rest[end+1:]
			if port != "" && !strings.HasPrefix(port, ":") {
				return result, invalid
			}
		} else if colon := strings.IndexByte(host, ':'); colon >= 0 {
			host = host[:colon]
		}
		if strings.HasPrefix(host, "v") || strings.HasPrefix(host, "V") {
			if !futureIP.MatchString(host) {
				return result, invalid
			}
		} else {
			ip, err := netip.ParseAddr(host)
			if err != nil || !ip.Is6() {
				return result, invalid
			}
		}
	} else if colon := strings.IndexByte(host, ':'); colon >= 0 {
		host = host[:colon]
	}
	normalizedInput := strings.NewReplacer("@", "", ":", "", "#", "", "?", "").Replace(netloc)
	normalized := norm.NFKC.String(normalizedInput)
	if normalizedInput != normalized && strings.ContainsAny(normalized, "/?#@:") {
		return result, invalid
	}
	result.Hostname = host
	if separator := strings.IndexByte(host, '%'); separator >= 0 {
		result.Hostname = strings.ToLower(host[:separator]) + host[separator:]
	} else {
		result.Hostname = strings.ToLower(host)
	}
	return result, nil
}
