package catalog

import "github.com/google/uuid"

// Old providers used canonical UUIDs, including those beginning with digits.
// Parse alone accepts aliases; exact String equality excludes URNs, braces,
// uppercase and compact spellings from this additional compatibility path.
func canonicalLegacyProviderID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}
