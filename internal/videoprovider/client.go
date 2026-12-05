package videoprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// Client requires an owner-supplied transport enforcing endpoint/DNS policy.
// It never follows redirects or retries. Local HTTP is useful for httptest and
// explicitly configured ZEALMAN hosts; no implicit default transport is used.
type Client struct {
	kind, root string
	http       *http.Client
	inline     InlineSink
}

func NewClient(kind, baseURL string, transport http.RoundTripper) (*Client, error) {
	if kind != AutoDL && kind != Zealman || transport == nil {
		return nil, fault("invalid_client", false, false)
	}
	baseURL = strings.TrimSpace(baseURL)
	if kind == AutoDL && baseURL == "" {
		baseURL = "https://www.autodl.art"
	}
	u, e := url.Parse(baseURL)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		return nil, fault("invalid_endpoint", false, false)
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if !strings.EqualFold(u.Hostname(), "localhost") && (ip == nil || !ip.IsLoopback()) {
			return nil, fault("invalid_endpoint", false, false)
		}
	}
	if kind == Zealman {
		u.RawQuery = ""
		u.ForceQuery = false
		u.Fragment = ""
		u.RawFragment = ""
	} else if u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return nil, fault("invalid_endpoint", false, false)
	}
	return &Client{kind: kind, root: strings.TrimRight(u.String(), "/"), http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (*Client) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "videoprovider.Client(private)") }
func (*Client) MarshalJSON() ([]byte, error) { return nil, fault("private_client", false, false) }
func authorize(ctx context.Context, a Access) error {
	if a.Authorize == nil || a.ResolveCredential == nil {
		return fault("authorization_unavailable", false, false)
	}
	if a.Authorize(ctx) != nil || ctx.Err() != nil {
		return fault("authorization_unavailable", false, false)
	}
	return nil
}

// request returns decoded positive facts alongside late-auth/read errors.
func (c *Client) request(ctx context.Context, a Access, method, path, contentType string, body []byte) (map[string]any, error) {
	if e := authorize(ctx, a); e != nil {
		return nil, e
	}
	key, e := a.ResolveCredential(ctx)
	if e != nil {
		return nil, fault("credential_unavailable", false, false)
	}
	if e = authorize(ctx, a); e != nil {
		return nil, e
	}
	timeout := 30 * time.Second
	if method == http.MethodPost {
		timeout = 120 * time.Second
	}
	var cancel context.CancelFunc
	var idleTimer *time.Timer
	if c.inline != nil && method == http.MethodGet {
		ctx, cancel, idleTimer = inlineContext(ctx, timeout)
	} else {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, method, c.root+path, bytes.NewReader(body))
	if e != nil {
		return nil, fault("invalid_request", false, false)
	}
	if c.kind == AutoDL {
		req.Header.Set("Authorization", key)
	} else if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	key = ""
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, e := c.http.Do(req)
	if idleTimer != nil {
		idleTimer.Stop()
		if resp != nil && resp.Body != nil {
			resp.Body = &idleInlineBody{resp.Body, idleTimer, timeout}
		}
	}
	if e != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		if authorize(ctx, a) != nil {
			return nil, fault("authorization_revoked", true, true)
		}
		return nil, fault("transport_unconfirmed", true, true)
	}
	var parsed map[string]any
	var parseErr, readErr error
	if c.inline != nil && method == http.MethodGet && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		parsed, parseErr = readInlineResponse(ctx, resp.Body, c.inline)
		if f, ok := parseErr.(*providerresult.Error); ok && f.Code == "response_interrupted" {
			readErr = parseErr
		}
	} else {
		raw, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
		readErr = e
		parsed, parseErr = decodeObject(raw, 2<<20)
	}
	closeErr := resp.Body.Close()
	// Check on every return path, after consuming/closing the response.
	authErr := authorize(ctx, a)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		parsed = nil
	}
	if authErr != nil {
		return parsed, fault("authorization_revoked", true, true)
	}
	if readErr != nil || closeErr != nil {
		return parsed, fault("response_interrupted", true, true)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500 {
			return nil, fault("http_transient", true, true)
		}
		return nil, fault("http_unconfirmed", true, true)
	}
	if parseErr != nil {
		if parsed != nil {
			return parsed, fault("response_interrupted", true, true)
		}
		return nil, fault("response_invalid", true, true)
	}
	return parsed, nil
}
func responseOK(kind string, m map[string]any) bool {
	if m == nil {
		return false
	}
	if kind == AutoDL {
		s, _ := m["code"].(string)
		return strings.ToLower(s) == "success"
	}
	return m["success"] != false && !truthy(m["error"])
}
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		return x != "0"
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}
func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func textValue(v any) string      { s, _ := v.(string); return s }

func (p Prepared) wire(refs []ReferenceValue) (map[string]any, error) {
	if p.payload == nil || len(refs) != len(p.slots) {
		return nil, fault("reference_mismatch", false, false)
	}
	total := int64(0)
	encodedReferences := int64(0)
	for i, r := range refs {
		if r.slot != p.slots[i] || r.size < 0 || r.value == "" || len(r.value) > 64<<20 || !validMIME(p.kind, p.model, r.slot.Kind, r.mime) {
			return nil, fault("reference_mismatch", false, false)
		}
		if p.kind == Zealman && len(r.value) > 8192 {
			return nil, fault("reference_limit", false, false)
		}
		// Bound JSON allocation before encoding, including Go's default HTML
		// escaping. Leave room for the bounded prompt, keys and parameters.
		encodedReferences += jsonStringBytes(r.value)
		if encodedReferences > (64<<20)-(1<<20) {
			return nil, fault("request_limit", false, false)
		}
		total += r.size
		if total > maxReferences {
			return nil, fault("reference_limit", false, false)
		}
		if p.kind == AutoDL && (r.slot.Kind == "image" && r.size > 30<<20 || r.slot.Kind == "audio" && r.size > 15<<20) {
			return nil, fault("reference_limit", false, false)
		}
	}
	ps := p.payload["workflow_parameters"].(map[string]any)
	values := map[string]any{}
	counters := map[string]int{}
	if p.kind == Zealman {
		values["prompt"] = p.payload["prompt"]
		values["value"] = p.payload["duration"]
		if p.model == U17 {
			values["aspect_ratio"] = ratios[p.payload["ratio"].(string)]
			values["megapixels"] = ps["megapixels"]
			values["value_2"] = ps["upscale_factor"]
		} else {
			values["param_4"] = ps["width"]
			values["param_5"] = ps["height"]
			values["seed"] = ps["seed"]
		}
	} else {
		w, _ := autoWorkflow(p.model)
		resolution := p.payload["resolution"].(string)
		if p.model == motion {
			resolution = map[string]string{"464x832": "464*832px(竖版)", "832x464": "832*464px(横版)"}[resolution]
		} else {
			resolution += map[string]string{"9:16": "竖", "16:9": "横", "1:1": "(1:1)"}[p.payload["ratio"].(string)]
		}
		values["resolution"] = resolution
		if w.prompt && p.payload["prompt"] != "" {
			values["prompt"] = p.payload["prompt"]
		}
		if p.model != motion {
			k := "duration"
			if !w.prompt {
				k = "audio_duration"
			}
			values[k] = p.payload["duration"]
		}
		for k, v := range ps {
			values[k] = v
		}
	}
	for _, r := range refs {
		kind := r.slot.Kind
		name := "ref_" + kind + "_" + fmtInt(int64(counters[kind]))
		value := r.value
		if p.kind == AutoDL {
			w, _ := autoWorkflow(p.model)
			value = strings.Replace(value, "data:audio/x-wav;", "data:audio/wav;", 1)
			value = strings.Replace(value, "data:audio/x-flac;", "data:audio/flac;", 1)
			if w.temporary {
				u, e := url.Parse(value)
				if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
					return nil, fault("temporary_url_required", false, false)
				}
			}
			if kind == "video" {
				name = "ref_video"
			} else if kind == "image" && w.single {
				name = "ref_image"
			} else if w.mode == "frames" {
				name = r.slot.Role
				if name != "first_frame" && name != "last_frame" {
					return nil, fault("reference_role", false, false)
				}
			}
		}
		values[name] = value
		counters[kind]++
	}
	if p.kind == Zealman {
		return map[string]any{"workflow_id": p.model, "input_values": values, "source": "api", "client_id": p.clientID}, nil
	}
	return values, nil
}
func jsonStringBytes(s string) int64 {
	n := int64(2)
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		switch {
		case r == '"' || r == '\\':
			n += 2
		case r < 0x20 || r == '<' || r == '>' || r == '&' || r == 0x2028 || r == 0x2029 || r == utf8.RuneError && size == 1:
			n += 6
		default:
			n += int64(size)
		}
	}
	return n
}
func validMIME(kind, model, media, mime string) bool {
	if kind == Zealman {
		switch media {
		case "image":
			return contains(mime, "image/png", "image/jpeg", "image/webp", "image/gif")
		case "audio":
			return contains(mime, "audio/mpeg", "audio/wav", "audio/x-wav")
		case "video":
			return contains(mime, "video/mp4", "video/quicktime")
		}
		return false
	}
	w, ok := autoWorkflow(model)
	if !ok {
		return false
	}
	switch media {
	case "image":
		return contains(mime, "image/png", "image/jpeg", "image/webp")
	case "audio":
		return contains(mime, "audio/mpeg", "audio/wav", "audio/x-wav") || w.flac && contains(mime, "audio/flac", "audio/x-flac")
	case "video":
		return contains(mime, "video/mp4", "video/webm")
	}
	return false
}
func contains(v string, values ...string) bool {
	for _, x := range values {
		if v == x {
			return true
		}
	}
	return false
}

// Submit must only be invoked after the owner durably marks a single issue
// attempt. It never retries, including on context cancellation or invalid JSON.
func (c *Client) Submit(ctx context.Context, a Access, p Prepared, refs []ReferenceValue) (Observation, error) {
	if p.kind != c.kind {
		return Observation{}, fault("protocol_mismatch", false, false)
	}
	wire, e := p.wire(refs)
	if e != nil {
		return Observation{}, e
	}
	raw, e := json.Marshal(wire)
	if e != nil || len(raw) > 64<<20 {
		return Observation{}, fault("request_limit", false, false)
	}
	path := "/api/workflow/generate"
	if c.kind == AutoDL {
		path = "/api/v1/comfyui/comfyui_workflow/" + url.PathEscape(p.model)
	}
	m, e := c.request(ctx, a, http.MethodPost, path, "application/json", raw)
	o := Observation{data: observationData{State: "unknown"}}
	if responseOK(c.kind, m) {
		id := textValue(m["prompt_id"])
		if c.kind == AutoDL {
			id = textValue(object(m["data"])["task_id"])
		}
		if strings.TrimSpace(id) != "" && len(id) <= 4096 {
			o.data.TaskID = id
			o.data.State = "pending"
		}
	}
	if e != nil {
		return o, e
	}
	if !o.HasTaskID() {
		return o, fault("submission_unconfirmed", true, true)
	}
	return o, nil
}

func (c *Client) Upload(ctx context.Context, a Access, r ReferenceStream) (Observation, error) {
	if c.kind != Zealman || !validMIME(Zealman, "", r.Slot.Kind, r.MIME) || r.Size < 0 || r.Size > maxReferences || r.Open == nil || !validUploadName(r.Name) || !strings.HasSuffix(r.Name, uploadSuffix(r.MIME)) {
		return Observation{}, fault("invalid_upload", false, false)
	}
	if e := authorize(ctx, a); e != nil {
		return Observation{}, e
	}
	source, e := r.Open(ctx)
	if e != nil {
		return Observation{}, fault("reference_unavailable", false, false)
	}
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+r.Name+`"`)
	h.Set("Content-Type", r.MIME)
	part, e := w.CreatePart(h)
	if e != nil {
		source.Close()
		return Observation{}, fault("upload_encoding", false, false)
	}
	n, readErr := io.Copy(part, io.LimitReader(source, r.Size+1))
	closeErr := source.Close()
	if readErr != nil || closeErr != nil || n != r.Size {
		return Observation{}, fault("reference_size_changed", false, false)
	}
	if e = w.WriteField("overwrite", "false"); e != nil {
		return Observation{}, fault("upload_encoding", false, false)
	}
	if e = w.Close(); e != nil {
		return Observation{}, fault("upload_encoding", false, false)
	}
	m, e := c.request(ctx, a, http.MethodPost, "/api/comfy/upload/file", w.FormDataContentType(), b.Bytes())
	o := Observation{data: observationData{State: "unknown"}}
	if responseOK(c.kind, m) {
		name, ok := m["name"].(string)
		sub, subOK := m["subfolder"].(string)
		if m["subfolder"] == nil {
			subOK = true
		}
		if ok && name != "" && subOK && len(name)+len(sub) < 8192 {
			if sub != "" {
				name = sub + "/" + name
			}
			o.data.UploadName = name
			o.data.State = "uploaded"
		}
	}
	if e != nil {
		return o, e
	}
	if o.data.UploadName == "" {
		return o, fault("upload_unconfirmed", true, true)
	}
	return o, nil
}
func uploadSuffix(mime string) string {
	return map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif", "audio/mpeg": ".mp3", "audio/wav": ".wav", "audio/x-wav": ".wav", "video/mp4": ".mp4", "video/quicktime": ".mov"}[mime]
}
func validUploadName(s string) bool {
	if !strings.HasPrefix(s, "fpl-") || len(s) > 128 || len(s) < 6 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}
