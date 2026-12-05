package taskstore

import "github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"

func legacyJSON(value any) ([]byte, error)  { return jsonio.PythonJSONCompact(value) }
func fingerprint(value any) (string, error) { return jsonio.PythonFingerprint(value) }
