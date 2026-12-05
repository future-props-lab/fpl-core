package videoreference

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This is the Source configured-provider policy, NOT result download policy:
// HTTPS may address a configured private service; HTTP is loopback-only.
func normalizeEndpoint(value string) (string, error) {
	raw := strings.TrimRight(strings.TrimSpace(value), "/")
	if raw == "" {
		return "", fail("endpoint_unconfigured", false, false)
	}
	if len(raw) > 16384 || !utf8.ValidString(raw) {
		return "", fail("invalid_endpoint", false, false)
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil {
		return "", fail("invalid_endpoint", false, false)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return raw, nil
	case "http":
		host := strings.ToLower(u.Hostname())
		ip := net.ParseIP(host)
		if host == "localhost" || ip != nil && ip.IsLoopback() {
			return raw, nil
		}
	}
	return "", fail("invalid_endpoint", false, false)
}
func sourceSpace(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f }
func validateResult(value, endpoint string) (string, error) {
	if len(value) > MaxResponseBytes || !utf8.ValidString(value) {
		return "", fail("upload_response_invalid", true, true)
	}
	result := strings.TrimFunc(value, sourceSpace)
	u, e := url.Parse(result)
	expected, expectedErr := url.Parse(endpoint)
	if e != nil || expectedErr != nil || strings.ToLower(u.Scheme) != "https" || u.Hostname() == "" || u.User != nil || strings.ToLower(u.Hostname()) != strings.ToLower(expected.Hostname()) || u.Path == "" || u.Path == "/" || u.Fragment != "" || strings.IndexFunc(result, sourceSpace) >= 0 {
		return "", fail("upload_response_invalid", true, true)
	}
	return result, nil
}
func responseURL(body []byte, endpoint string) (string, error) {
	if len(body) > MaxResponseBytes || !utf8.Valid(body) {
		return "", fail("upload_response_invalid", true, true)
	}
	result := string(body)
	if endpoint == TempfileEndpoint {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		var m map[string]any
		if decoder.Decode(&m) != nil || decoder.Decode(new(any)) != io.EOF || m["success"] != true {
			return "", fail("upload_response_invalid", true, true)
		}
		files, ok := m["files"].([]any)
		if !ok || len(files) != 1 {
			return "", fail("upload_response_invalid", true, true)
		}
		file, ok := files[0].(map[string]any)
		if !ok {
			return "", fail("upload_response_invalid", true, true)
		}
		id, ok := file["id"].(string)
		if !ok || id == "" {
			return "", fail("upload_response_invalid", true, true)
		}
		for _, r := range id {
			if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
				return "", fail("upload_response_invalid", true, true)
			}
		}
		result = "https://tempfile.org/" + id + "/download"
	}
	return validateResult(result, endpoint)
}
