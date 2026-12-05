package jsonio

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"strings"
)

// Integer64 accepts JSON numbers representing exact signed integers, including
// 1.0 and 1e0 used by existing Pydantic clients, without rounding large revisions
// through float64. Strings, booleans and fractional values are rejected.
type Integer64 int64

func (n *Integer64) UnmarshalJSON(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	invalid := errors.New("需要精确的 64 位 JSON 整数")
	if len(raw) == 0 || len(raw) > 128 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) || !json.Valid(raw) {
		return invalid
	}
	text := string(raw)
	if index := strings.IndexAny(text, "eE"); index >= 0 {
		exponent, err := strconv.ParseInt(text[index+1:], 10, 16)
		if err != nil || exponent < -128 || exponent > 128 {
			return invalid
		}
	}
	value, ok := new(big.Rat).SetString(text)
	if !ok || !value.IsInt() || !value.Num().IsInt64() {
		return invalid
	}
	*n = Integer64(value.Num().Int64())
	return nil
}
