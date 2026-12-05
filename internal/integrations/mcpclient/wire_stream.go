package mcpclient

import (
	"bytes"
	"io"
	"sync"
)

type observedWriter struct {
	io.WriteCloser
	mu     sync.Mutex
	frames jsonFrames
}

func (w *observedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.frames.feed(data)
	return w.WriteCloser.Write(data)
}

type observedReader struct {
	io.ReadCloser
	frames jsonFrames
	events *sseFrames
}

func (r *observedReader) Read(data []byte) (int, error) {
	n, err := r.ReadCloser.Read(data)
	if r.events != nil {
		r.events.feed(data[:n])
		if err == io.EOF {
			r.events.finish()
		}
	} else {
		r.frames.feed(data[:n])
	}
	return n, err
}

// SSE observation supports CR, LF, CRLF, comments, and multi-line data fields.
// It observes results only: delivery, reconnection and protocol handling remain
// the official SDK's responsibility.
type sseFrames struct {
	line, data   []byte
	cr, overflow bool
	emit         func([]byte)
}

func (s *sseFrames) feed(data []byte) {
	for _, value := range data {
		if s.cr {
			s.cr = false
			if value == '\n' {
				continue
			}
		}
		if value == '\r' || value == '\n' {
			s.endLine()
			s.cr = value == '\r'
			continue
		}
		if len(s.line) < FrameLimit {
			s.line = append(s.line, value)
		} else {
			s.overflow = true
		}
	}
}
func (s *sseFrames) endLine() {
	if len(s.line) == 0 {
		if !s.overflow && len(s.data) > 0 {
			s.emit(bytes.TrimSuffix(s.data, []byte{'\n'}))
		}
		s.data = s.data[:0]
		s.overflow = false
		return
	}
	field, value, hasColon := bytes.Cut(s.line, []byte{':'})
	if bytes.Equal(field, []byte("data")) {
		if !hasColon {
			value = nil
		}
		value = bytes.TrimPrefix(value, []byte{' '})
		if len(s.data)+len(value)+1 <= FrameLimit && !s.overflow {
			s.data = append(s.data, value...)
			s.data = append(s.data, '\n')
		} else {
			s.overflow = true
			s.data = nil
		}
	}
	s.line = s.line[:0]
}
func (s *sseFrames) finish() {
	if len(s.line) > 0 {
		s.endLine()
	}
	if len(s.data) > 0 {
		s.line = nil
		s.endLine()
	}
}
