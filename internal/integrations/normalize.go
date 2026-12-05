package integrations

import (
	"bytes"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/integrations/httpendpoint"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"regexp"
	"slices"
	"strings"
)

var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validHeader(name string) bool {
	return headerName.MatchString(name) && !slices.Contains([]string{"connection", "content-length", "host", "transfer-encoding"}, strings.ToLower(name))
}
func cleanTags(tags []string) []string {
	out := []string{}
	for _, tag := range tags {
		tag = textutil.Trim(tag)
		if tag != "" && !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	return out
}

// Configuration accepts explicitly configured local services. Saving never
// resolves DNS, follows redirects, contacts the URL or starts a stdio process.
func normalizeURL(value string) (string, error) {
	value, err := httpendpoint.Normalize(value)
	if err != nil {
		return "", invalid()
	}
	return value, nil
}
func normalizeBody(model string, raw json.RawMessage, out any) error {
	bundle, err := mutationContracts()
	if err != nil {
		return err
	}
	value, err := bundle.Normalize(model, raw)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.UseNumber()
	return decoder.Decode(out)
}
func encrypted(cipher CredentialCipher, value string, clear bool, create bool) (*string, error) {
	if value != "" {
		if cipher == nil {
			return nil, invalid()
		}
		v, err := cipher.Encrypt(value)
		return &v, err
	}
	if clear || create {
		v := ""
		return &v, nil
	}
	return nil, nil
}
func encryptedMap(cipher CredentialCipher, values map[string]string, clear, create bool) (*string, []string, error) {
	if len(values) > 0 {
		raw, err := json.Marshal(values)
		if err != nil {
			return nil, nil, err
		}
		ciphertext, err := encrypted(cipher, string(raw), false, false)
		keys := []string{}
		for key := range values {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		return ciphertext, keys, err
	}
	v, err := encrypted(cipher, "", clear, create)
	if v != nil {
		return v, []string{}, err
	}
	return nil, nil, err
}
