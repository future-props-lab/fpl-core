// Package fault carries public, secret-free errors across service boundaries.
package fault

import (
	"encoding/json"
	"errors"
	"net/http"
)

type Error struct {
	Code             string          `json:"code"`
	Detail           string          `json:"detail"`
	Status           int             `json:"-"`
	Current          json.RawMessage `json:"current,omitempty"`
	ExpectedRevision *int64          `json:"expected_revision,omitempty"`
	CurrentRevision  *int64          `json:"current_revision,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }
func New(status int, code, detail string) *Error {
	return &Error{Status: status, Code: code, Detail: detail}
}

func Revision(expected, current int64, snapshot any) error {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return &Error{Status: 409, Code: "revision_conflict", Detail: "内容已被其他操作更新", Current: raw, ExpectedRevision: &expected, CurrentRevision: &current}
}

// WriteProblem preserves the workshop problem-details envelope without exposing internal errors.
func WriteProblem(w http.ResponseWriter, r *http.Request, err error) {
	e := New(500, "internal_error", "服务暂时无法完成请求")
	var public *Error
	if errors.As(err, &public) {
		e = public
	}
	body := map[string]any{"type": "about:blank", "title": e.Detail, "status": e.Status, "detail": e.Detail, "instance": r.URL.Path, "code": e.Code}
	if len(e.Current) > 0 {
		body["current"] = e.Current
	}
	if e.ExpectedRevision != nil {
		body["expected_revision"] = *e.ExpectedRevision
	}
	if e.CurrentRevision != nil {
		body["current_revision"] = *e.CurrentRevision
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(body)
}

// Write never exposes an arbitrary internal error (which may contain a DSN or credential).
func Write(w http.ResponseWriter, err error) {
	e := New(http.StatusInternalServerError, "internal_error", "服务暂时无法完成请求")
	var public *Error
	if errors.As(err, &public) {
		e = public
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(e)
}
