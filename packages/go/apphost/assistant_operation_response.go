package apphost

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const operationResultLimit = 1 << 20

// A bounded writer is used instead of httptest or an unbounded response buffer.
type operationResponse struct {
	header   http.Header
	status   int
	body     bytes.Buffer
	overflow bool
}

func (w *operationResponse) Header() http.Header { return w.header }
func (w *operationResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *operationResponse) Write(value []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	if w.body.Len()+len(value) > operationResultLimit {
		w.overflow = true
		return 0, io.ErrShortWrite
	}
	return w.body.Write(value)
}
func (w *operationResponse) result() (json.RawMessage, int, error) {
	if w.overflow {
		return nil, 0, fault.New(422, "result_too_large", "操作结果超过1MiB")
	}
	if w.status == 0 {
		w.status = 200
	}
	encoding := w.header.Get("Content-Encoding")
	if encoding != "" && encoding != "identity" {
		return nil, 0, fault.New(422, "unsupported_result", "不支持此结果编码")
	}
	if w.status < 200 || w.status >= 300 {
		problem := &fault.Error{}
		_ = json.Unmarshal(w.body.Bytes(), problem)
		problem.Status = w.status
		if w.status < 400 || w.status > 599 {
			problem.Status = 422
		}
		if problem.Code == "" {
			problem.Code = "operation_failed"
		}
		if problem.Detail == "" {
			problem.Detail = "业务读取失败"
		}
		return nil, 0, problem
	}
	content, _, err := mime.ParseMediaType(w.header.Get("Content-Type"))
	if err != nil || content != "application/json" || !json.Valid(w.body.Bytes()) {
		return nil, 0, fault.New(422, "unsupported_result", "此读取接口未返回JSON结果")
	}
	return json.RawMessage(w.body.Bytes()), w.status, nil
}
