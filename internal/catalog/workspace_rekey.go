package catalog

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/secrets"
)

// RekeyWorkspaceConfig is private original-account handover, distinct from the
// user's key-free configuration export. IDs, revisions and unknown metadata
// stay intact; only explicitly known encrypted credential fields are rekeyed.
func RekeyWorkspaceConfig(id string, raw json.RawMessage, source, target *secrets.Cipher) (json.RawMessage, error) {
	oldDomain, e := source.SourceImportDomain()
	if e != nil {
		return nil, e
	}
	newDomain, e := target.SourceImportDomain()
	if e != nil {
		return nil, e
	}
	if oldDomain == newDomain {
		return nil, fmt.Errorf("应用交接必须使用独立加密域")
	}
	if strings.HasPrefix(id, "credential:") {
		var encoded string
		if json.Unmarshal(raw, &encoded) != nil {
			return nil, sourceCatalogApplyError()
		}
		if encoded == "" {
			return append(json.RawMessage(nil), raw...), nil
		}
		encoded, e = legacyReencrypt(source, target, encoded)
		if e != nil {
			return nil, e
		}
		return json.Marshal(encoded)
	}
	if id == "_go_source_catalog_retired_v1" {
		var archive map[string]json.RawMessage
		if json.Unmarshal(raw, &archive) != nil || archive == nil {
			return nil, sourceCatalogApplyError()
		}
		var providers []map[string]json.RawMessage
		if json.Unmarshal(archive["model_providers"], &providers) != nil {
			return nil, sourceCatalogApplyError()
		}
		for _, p := range providers {
			credential, ok := p["account_credential"]
			if !ok || string(credential) == "null" {
				continue
			}
			var fields map[string]json.RawMessage
			var algorithm, encoded string
			if json.Unmarshal(credential, &fields) != nil || fields == nil || json.Unmarshal(fields["encryption"], &algorithm) != nil || algorithm != "fpl-account-fernet-v1" || json.Unmarshal(fields["ciphertext"], &encoded) != nil {
				return nil, sourceCatalogApplyError()
			}
			encoded, e = legacyReencrypt(source, target, encoded)
			if e != nil {
				return nil, e
			}
			fields["ciphertext"], _ = json.Marshal(encoded)
			p["account_credential"], _ = json.Marshal(fields)
		}
		archive["model_providers"], _ = json.Marshal(providers)
		return json.Marshal(archive)
	}
	switch id {
	case "catalog", "connections", "defaults", "settings":
		return append(json.RawMessage(nil), raw...), nil
	}
	return nil, sourceCatalogApplyError()
}
