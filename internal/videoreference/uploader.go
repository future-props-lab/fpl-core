// Package videoreference implements the explicitly configured temporary media
// upload service used by AutoDL's TITI/TITIM workflows. It owns no tasks/retries.
package videoreference

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/google/uuid"
)

const TempfileEndpoint = "https://tempfile.org/api/upload/local"
const MaxResponseBytes = 4096
const MaxReferenceBytes = 45 << 20

type ResolveEndpoint func(context.Context) (string, error)
type Uploader struct {
	resolve ResolveEndpoint
	client  *http.Client
}

func New(resolve ResolveEndpoint, transport http.RoundTripper) (*Uploader, error) {
	if resolve == nil || transport == nil {
		return nil, fail("configuration_required", false, false)
	}
	return &Uploader{resolve, &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (*Uploader) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "videoreference.Uploader(private)") }
func (*Uploader) MarshalJSON() ([]byte, error) { return nil, fail("private_uploader", false, false) }

// Configured is a live, read-only pre-admission check. It resolves the owning
// account's current setting and applies the same Source endpoint policy as
// Upload, without a network request or access to reference bytes.
func (u *Uploader) Configured(ctx context.Context) error {
	if u == nil || u.resolve == nil || u.client == nil {
		return fail("configuration_required", false, false)
	}
	if ctx.Err() != nil {
		return fail("upload_cancelled", false, false)
	}
	endpoint, e := u.resolve(ctx)
	if e != nil {
		return fail("endpoint_unavailable", false, false)
	}
	if ctx.Err() != nil {
		return fail("upload_cancelled", false, false)
	}
	_, e = normalizeEndpoint(endpoint)
	return e
}

type Error struct {
	Code                 string
	Attempted, Uncertain bool
}

func (e *Error) Error() string                           { return "temporary reference upload: " + e.Code }
func fail(code string, attempted, uncertain bool) *Error { return &Error{code, attempted, uncertain} }
func authorized(ctx context.Context, check func(context.Context) error) error {
	if check == nil {
		return fail("authorization_required", false, false)
	}
	if check(ctx) != nil {
		return fail("authorization_revoked", false, false)
	}
	if ctx.Err() != nil {
		return fail("upload_cancelled", false, false)
	}
	return nil
}

type referenceFacts struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Role string `json:"role,omitempty"`
}
type uploadFacts struct {
	Version          int            `json:"version"`
	Stage            string         `json:"stage"`
	Reference        referenceFacts `json:"reference"`
	MIME             string         `json:"mime"`
	Bytes            int64          `json:"bytes"`
	SHA256           string         `json:"sha256"`
	UploadName       string         `json:"upload_name"`
	EndpointSHA256   string         `json:"endpoint_sha256"`
	Attempted        bool           `json:"attempted"`
	HTTPStatus       int            `json:"http_status,omitempty"`
	ResponseComplete bool           `json:"response_complete"`
	ResultURL        string         `json:"result_url,omitempty"`
	Confirmed        bool           `json:"confirmed"`
	Problem          string         `json:"problem,omitempty"`
}

func hashBytes(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func observeFacts(f uploadFacts, observe func(taskstore.ModelObservation) error) error {
	raw, e := json.Marshal(struct {
		TemporaryReference uploadFacts `json:"temporary_reference"`
	}{f})
	if e != nil || len(raw) > 32<<10 {
		return fail("observation_invalid", f.Attempted, true)
	}
	if e = observe(taskstore.ModelObservation{Private: raw}); e != nil {
		return fail("observation_unconfirmed", f.Attempted, true)
	}
	return nil
}

// Upload returns a positive URL candidate alongside late authorization/read/
// observation errors. Only nil error permits the caller to continue generation.
// Facts are private Observations, never a public partial result or task Outcome.
func (u *Uploader) Upload(ctx context.Context, slot videoprovider.ReferenceSlot, data []byte, mime string, check func(context.Context) error, observe func(taskstore.ModelObservation) error) (string, error) {
	if u == nil || u.resolve == nil || u.client == nil || observe == nil {
		return "", fail("configuration_required", false, false)
	}
	if e := authorized(ctx, check); e != nil {
		return "", e
	}
	extension, ok := referenceType(slot, mime, len(data))
	if !ok {
		return "", fail("invalid_reference", false, false)
	}
	frozen := bytes.Clone(data)
	endpoint, e := u.resolve(ctx)
	if e != nil {
		return "", fail("endpoint_unavailable", false, false)
	}
	endpoint, e = normalizeEndpoint(endpoint)
	if e != nil {
		return "", e
	}
	if e = authorized(ctx, check); e != nil {
		return "", e
	}
	id, e := uuid.NewRandom()
	if e != nil {
		return "", fail("upload_name_unavailable", false, false)
	}
	name := strings.ReplaceAll(id.String(), "-", "") + extension
	// Freeze the authorized bytes: no concurrent caller mutation can make the
	// recorded digest differ from the actual multipart payload.
	facts := uploadFacts{Version: 1, Stage: "prepared", Reference: referenceFacts{slot.ID, slot.Kind, slot.Role}, MIME: mime, Bytes: int64(len(frozen)), SHA256: hashBytes(frozen), UploadName: name, EndpointSHA256: hashBytes([]byte(endpoint))}
	body, contentType, length, e := multipartBody(endpoint, name, mime, frozen)
	if e != nil {
		return "", e
	}
	request, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if e != nil {
		return "", fail("invalid_endpoint", false, false)
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Accept-Encoding", "gzip, deflate")
	request.ContentLength = length
	// Retain the exact frozen upload binding before the sole POST. This does not
	// establish the model's issue authority; the root Driver owns that boundary.
	if e = observeFacts(facts, observe); e != nil {
		return "", e
	}
	if e = authorized(ctx, check); e != nil {
		return "", e
	}
	facts.Stage = "upload_started"
	if e = observeFacts(facts, observe); e != nil {
		return "", e
	}
	if e = authorized(ctx, check); e != nil {
		return "", e
	}
	facts.Attempted = true
	response, requestErr := u.client.Do(request)
	var operationErr error
	if requestErr != nil {
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		operationErr = fail("upload_network_unconfirmed", true, true)
	} else if response == nil || response.Body == nil {
		operationErr = fail("upload_response_invalid", true, true)
	} else {
		facts.HTTPStatus = response.StatusCode
		if response.StatusCode >= 400 {
			response.Body.Close()
			operationErr = fail("upload_http_unconfirmed", true, true)
		} else {
			raw, complete, readErr := readResponse(response)
			facts.ResponseComplete = complete
			if utf8.Valid(raw) && len(raw) <= MaxResponseBytes {
				candidate, parseErr := responseURL(raw, endpoint)
				if parseErr == nil {
					facts.ResultURL = candidate
				} else if readErr == nil {
					operationErr = parseErr
				}
			} else if readErr == nil {
				operationErr = fail("upload_response_invalid", true, true)
			}
			if readErr != nil {
				operationErr = readErr
			}
			if facts.ResultURL == "" && operationErr == nil {
				operationErr = fail("upload_response_invalid", true, true)
			}
			facts.Confirmed = complete && operationErr == nil && facts.ResultURL != ""
		}
	}
	if authErr := authorized(ctx, check); authErr != nil {
		operationErr = fail(authErr.(*Error).Code, true, true)
	}
	if operationErr != nil {
		facts.Problem = operationErr.(*Error).Code
	}
	facts.Stage = "observed"
	observeErr := observeFacts(facts, observe)
	if observeErr != nil {
		return facts.ResultURL, observeErr
	}
	// Observation persistence is another asynchronous boundary: revocation here
	// cannot retract true received facts but must prevent the paid submit.
	if authErr := authorized(ctx, check); authErr != nil {
		return facts.ResultURL, fail(authErr.(*Error).Code, true, true)
	}
	return facts.ResultURL, operationErr
}
func referenceType(slot videoprovider.ReferenceSlot, mime string, size int) (string, bool) {
	if slot.ID == "" || len(slot.ID) > 1024 || !utf8.ValidString(slot.ID) || !contains(slot.Role, "", "reference") || size < 0 || size > MaxReferenceBytes {
		return "", false
	}
	if slot.Kind == "image" && size <= 30<<20 {
		switch mime {
		case "image/jpeg":
			return ".jpg", true
		case "image/png":
			return ".png", true
		case "image/webp":
			return ".webp", true
		}
	}
	if slot.Kind == "video" {
		switch mime {
		case "video/mp4":
			return ".mp4", true
		case "video/webm":
			return ".webm", true
		}
	}
	return "", false
}
func contains(s string, values ...string) bool {
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}
func multipartBody(endpoint, name, mime string, data []byte) (io.Reader, string, int64, error) {
	var metadata bytes.Buffer
	writer := multipart.NewWriter(&metadata)
	field := "file"
	if endpoint == TempfileEndpoint {
		field = "files"
		if e := writer.WriteField("expiryHours", "1"); e != nil {
			return nil, "", 0, fail("multipart_invalid", false, false)
		}
	}
	headers := textproto.MIMEHeader{}
	headers.Set("Content-Disposition", `form-data; name="`+field+`"; filename="`+name+`"`)
	headers.Set("Content-Type", mime)
	if _, e := writer.CreatePart(headers); e != nil {
		return nil, "", 0, fail("multipart_invalid", false, false)
	}
	split := metadata.Len()
	if e := writer.Close(); e != nil {
		return nil, "", 0, fail("multipart_invalid", false, false)
	}
	prefix, suffix := metadata.Bytes()[:split], metadata.Bytes()[split:]
	return io.MultiReader(bytes.NewReader(prefix), bytes.NewReader(data), bytes.NewReader(suffix)), writer.FormDataContentType(), int64(len(prefix) + len(data) + len(suffix)), nil
}
