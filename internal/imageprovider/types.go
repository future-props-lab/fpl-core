package imageprovider

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"io"
)

type Access struct {
	Authorize         func(context.Context) error
	ResolveCredential func(context.Context) (string, error)
}
type Reference struct {
	slot   ReferenceSlot
	mime   string
	size   int64
	sha256 string
	open   func(context.Context) (io.ReadCloser, error)
}

func (Reference) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "imageprovider.Reference(private)") }
func (Reference) MarshalJSON() ([]byte, error) { return nil, failure("private_reference", false) }
func NewReference(slot ReferenceSlot, mime string, size int64, sha256 string, open func(context.Context) (io.ReadCloser, error)) (Reference, error) {
	if !validID(slot.ID) || !validMIME(mime) || size < 0 || size > MaxReferenceBytes || !validSHA(sha256) || open == nil {
		return Reference{}, failure("invalid_reference", false)
	}
	return Reference{slot, mime, size, sha256, open}, nil
}
func validMIME(mime string) bool {
	return mime == "image/png" || mime == "image/jpeg" || mime == "image/webp"
}
func validSHA(s string) bool {
	raw, e := hex.DecodeString(s)
	return e == nil && len(raw) == 32 && hex.EncodeToString(raw) == s
}

type observationData struct {
	State      string                        `json:"state"`
	HTTPStatus int                           `json:"http_status,omitempty"`
	ResultURL  string                        `json:"result_url,omitempty"`
	Inline     *providerresult.InlineSummary `json:"inline_result,omitempty"`
}
type Observation struct {
	data      observationData
	inline    providerresult.InlineResult
	hasInline bool
}

func (Observation) Format(s fmt.State, _ rune)                          { fmt.Fprint(s, "imageprovider.Observation(private)") }
func (Observation) MarshalJSON() ([]byte, error)                        { return nil, failure("private_observation", false) }
func (o Observation) PrivateJSON() ([]byte, error)                      { return json.Marshal(o.data) }
func (o Observation) State() string                                     { return o.data.State }
func (o Observation) HasResultURL() bool                                { return o.data.ResultURL != "" || o.hasInline }
func (o Observation) InlineResult() (providerresult.InlineResult, bool) { return o.inline, o.hasInline }
func authorize(ctx context.Context, a Access) error {
	if a.Authorize == nil || a.ResolveCredential == nil || ctx.Err() != nil || a.Authorize(ctx) != nil {
		return failure("authorization_unavailable", false)
	}
	return nil
}
