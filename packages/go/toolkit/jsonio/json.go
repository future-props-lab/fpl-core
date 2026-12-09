// Package jsonio implements bounded, strict JSON messages for public APIs.
package jsonio

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const DefaultLimit int64 = 2 << 20

func Decode[T any](w http.ResponseWriter, r *http.Request, limit int64) (T, error) {
	var result T
	if limit <= 0 {
		limit = DefaultLimit
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	d.UseNumber()
	if err := d.Decode(&result); err != nil {
		return result, decodeProblem(err)
	}
	var trailing any
	if err := d.Decode(&trailing); err != io.EOF {
		if err != nil {
			return result, decodeProblem(err)
		}
		return result, fault.New(422, "invalid_request", "请求只能包含一份JSON内容，请勿连续拼接多个对象")
	}
	return result, nil
}

func Write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	_ = e.Encode(value)
}

// Bytes returns deterministic JSON for the Go protocol (separately versioned from legacy fingerprints).
func Bytes(value any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte{'\n'}), nil
}
