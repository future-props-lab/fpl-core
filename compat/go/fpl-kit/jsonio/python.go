// Package jsonio preserves the original fpl-kit import path.
package jsonio

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func PythonJSONCompact(value any) ([]byte, error) {
	return toolkit.PythonJSONCompact(value)
}

func PythonJSON(value any) ([]byte, error) {
	return toolkit.PythonJSON(value)
}

func PythonJSONASCII(value any) ([]byte, error) {
	return toolkit.PythonJSONASCII(value)
}

func PythonJSONASCIICompact(value any) ([]byte, error) {
	return toolkit.PythonJSONASCIICompact(value)
}

func PythonFingerprint(value any) (string, error) {
	return toolkit.PythonFingerprint(value)
}
