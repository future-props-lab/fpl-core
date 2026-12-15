// Package httpstream writes HTTP event frames without owning polling, data or authorization.
package httpstream

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Writer owns only the response's framing and transport controls. Callers retain
// headers, cursors, pagination, heartbeat timing, authorization and cancellation.
type Writer struct {
	output  http.ResponseWriter
	control *http.ResponseController
}

func NewWriter(w http.ResponseWriter) *Writer {
	return &Writer{output: w, control: http.NewResponseController(w)}
}

func (w *Writer) SetWriteDeadline(deadline time.Time) error {
	return w.control.SetWriteDeadline(deadline)
}
func (w *Writer) Flush() error { return w.control.Flush() }
func (w *Writer) KeepAlive() error {
	_, err := io.WriteString(w.output, ": keep-alive\n\n")
	return err
}

// Event writes one cursor-bearing JSON event. A failed encoding writes no frame.
func (w *Writer) Event(sequence int64, kind string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w.output, "id: %d\nevent: %s\ndata: %s\n\n", sequence, kind, raw)
	return err
}

// Data writes a JSON event without advancing the caller's event cursor.
func (w *Writer) Data(kind string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w.output, "event: %s\ndata: %s\n\n", kind, raw)
	return err
}
