package httpstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestEventAndDataMatchJSONWireFrames(t *testing.T) {
	response := httptest.NewRecorder()
	response.Header().Set("Cache-Control", "caller-policy")
	writer := NewWriter(response)
	values := []any{map[string]any{"message": "<图像>\n更新", "value": json.Number("9007199254740993")}, []string{}, nil}
	var expected bytes.Buffer
	for index, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.Event(int64(index+1), "progress", value); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&expected, "id: %d\nevent: progress\ndata: %s\n\n", index+1, raw)
	}
	final := map[string]any{"status": "completed"}
	raw, _ := json.Marshal(final)
	if err := writer.Data("settled", final); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&expected, "event: settled\ndata: %s\n\n", raw)
	if err := writer.KeepAlive(); err != nil {
		t.Fatal(err)
	}
	expected.WriteString(": keep-alive\n\n")
	if response.Body.String() != expected.String() {
		t.Fatal(response.Body.String(), expected.String())
	}
	if err := writer.Flush(); err != nil || !response.Flushed {
		t.Fatal(err, response.Flushed)
	}
	if !reflect.DeepEqual(response.Header().Values("Cache-Control"), []string{"caller-policy"}) {
		t.Fatal("writer changed caller policy")
	}
}

type failureResponse struct {
	header   http.Header
	err      error
	deadline time.Time
	flushed  bool
}

func (r *failureResponse) Header() http.Header                    { return r.header }
func (r *failureResponse) WriteHeader(int)                        {}
func (r *failureResponse) Write([]byte) (int, error)              { return 0, r.err }
func (r *failureResponse) FlushError() error                      { r.flushed = true; return r.err }
func (r *failureResponse) SetWriteDeadline(value time.Time) error { r.deadline = value; return r.err }

func TestFailuresAndControlsRemainVisibleToCaller(t *testing.T) {
	broken := errors.New("writer disconnected")
	response := &failureResponse{header: http.Header{}, err: broken}
	writer := NewWriter(response)
	for _, err := range []error{writer.Event(1, "progress", true), writer.Data("settled", nil), writer.KeepAlive(), writer.Flush()} {
		if !errors.Is(err, broken) {
			t.Fatal(err)
		}
	}
	deadline := time.Unix(123, 0)
	if err := writer.SetWriteDeadline(deadline); !errors.Is(err, broken) || response.deadline != deadline || !response.flushed {
		t.Fatal(err, response)
	}
	invalid := httptest.NewRecorder()
	other := NewWriter(invalid)
	if other.Event(1, "invalid", make(chan int)) == nil || other.Data("invalid", make(chan int)) == nil || invalid.Body.Len() != 0 {
		t.Fatal("invalid JSON published a partial frame")
	}
}
