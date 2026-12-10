package protocol

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

type SegmentTarget struct {
	Project  string  `json:"project_id"`
	Expected *int64  `json:"expected_revision"`
	NewTitle *string `json:"new_title"`
}

// Field order and explicit nulls match SegmentHandoff.model_dump_json().
type SegmentHandoff struct {
	SourceProject string        `json:"source_project_id"`
	Task          string        `json:"task_id"`
	ManifestSHA   string        `json:"manifest_sha256"`
	Target        SegmentTarget `json:"target"`
}
type SegmentDescription struct {
	Filename string `json:"filename"`
	MIME     string `json:"mime_type"`
	Bytes    int64  `json:"byte_size"`
	SHA      string `json:"content_sha256"`
}
type SegmentManifest struct {
	Files  []SegmentDescription `json:"files"`
	Target *SegmentTarget       `json:"target,omitempty"`
	Labels []string             `json:"labels,omitempty"`
}

var segmentID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func segmentInvalid() error {
	return fault.New(422, "segment_handoff_invalid", "分段交接描述、目标或清单无效")
}

// orderedSegmentJSON matches Pydantic model field order, Unicode and compact separators.
func orderedSegmentJSON(value any) ([]byte, error) {
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	if err := e.Encode(value); err != nil {
		return nil, err
	}
	raw := bytes.TrimSuffix(out.Bytes(), []byte("\n"))
	result := []byte{}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			if i+5 < len(raw) && (string(raw[i:i+6]) == `\u2028` || string(raw[i:i+6]) == `\u2029`) {
				if raw[i+5] == '8' {
					result = append(result, []byte(" ")...)
				} else {
					result = append(result, []byte(" ")...)
				}
				i += 5
				continue
			}
			result = append(result, raw[i], raw[i+1])
			i++
			continue
		}
		result = append(result, raw[i])
	}
	return result, nil
}
func segmentHash(value any) (string, error) {
	raw, e := orderedSegmentJSON(value)
	if e != nil {
		return "", e
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (t SegmentTarget) Validate() error {
	if !segmentID.MatchString(t.Project) || (t.Expected == nil) == (t.NewTitle == nil) {
		return segmentInvalid()
	}
	if t.Expected != nil && (*t.Expected < 0 || *t.Expected == math.MaxInt64) {
		return segmentInvalid()
	}
	if t.NewTitle != nil {
		u, e := uuid.Parse(t.Project)
		if e != nil || u.String() != t.Project || strings.TrimSpace(*t.NewTitle) == "" || utf8.RuneCountInString(*t.NewTitle) > 120 {
			return segmentInvalid()
		}
	}
	return nil
}
func (s SegmentHandoff) Validate() error {
	u, e := uuid.Parse(s.Task)
	if e != nil || u.String() != s.Task || !segmentID.MatchString(s.SourceProject) || !checksumPattern.MatchString(s.ManifestSHA) {
		return segmentInvalid()
	}
	return s.Target.Validate()
}
func (s SegmentHandoff) Digest() (string, error) {
	if e := s.Validate(); e != nil {
		return "", e
	}
	return segmentHash(s)
}
func (m SegmentManifest) Digest() (string, error) {
	if len(m.Files) < 1 || len(m.Files) > 100 {
		return "", segmentInvalid()
	}
	var total int64
	for _, f := range m.Files {
		if !strings.HasSuffix(f.Filename, ".mp4") || strings.ContainsAny(f.Filename, "/\\\x00\r\n") || f.MIME != "video/mp4" || f.Bytes < 1 || f.Bytes > 2<<30 || !checksumPattern.MatchString(f.SHA) {
			return "", segmentInvalid()
		}
		total += f.Bytes
		if total > 8<<30 {
			return "", segmentInvalid()
		}
	}
	if m.Target == nil {
		if m.Labels != nil {
			return "", segmentInvalid()
		}
	} else {
		if e := m.Target.Validate(); e != nil {
			return "", e
		}
		if len(m.Labels) != len(m.Files) {
			return "", segmentInvalid()
		}
		for _, s := range m.Labels {
			if strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > 120 {
				return "", segmentInvalid()
			}
		}
	}
	type target struct {
		Project  string  `json:"project_id"`
		Expected *int64  `json:"expected_revision,omitempty"`
		NewTitle *string `json:"new_title,omitempty"`
	}
	var dst *target
	if m.Target != nil {
		dst = &target{m.Target.Project, m.Target.Expected, m.Target.NewTitle}
	}
	return segmentHash(struct {
		Files  []SegmentDescription `json:"files"`
		Target *target              `json:"target,omitempty"`
		Labels []string             `json:"labels,omitempty"`
	}{m.Files, dst, m.Labels})
}
func DecodeSegmentHandoff(raw []byte) (SegmentHandoff, error) {
	var s SegmentHandoff
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var extra any
	if d.Decode(&s) != nil || d.Decode(&extra) != io.EOF {
		return s, segmentInvalid()
	}
	return s, s.Validate()
}

func (s SegmentHandoff) ValidateManifest(m SegmentManifest) error {
	if e := s.Validate(); e != nil {
		return e
	}
	d, e := m.Digest()
	if e != nil {
		return e
	}
	if d != s.ManifestSHA || m.Target == nil {
		return segmentInvalid()
	}
	a, _ := json.Marshal(s.Target)
	b, _ := json.Marshal(m.Target)
	if string(a) != string(b) {
		return segmentInvalid()
	}
	return nil
}
