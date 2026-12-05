package mcpclient

import (
	"bytes"
	"encoding/json"
	"strconv"
	"sync"
)

// wireCapture only observes bounded frames. The SDK still owns protocol
// validation and request lifetimes; captured values are used only after its
// corresponding RPC succeeds. IDs bind raw results to the actual request.
type wireCapture struct {
	mu      sync.Mutex
	pending map[string]string
	results map[string][]json.RawMessage
	bytes   int
}

func newWireCapture() *wireCapture {
	return &wireCapture{pending: map[string]string{}, results: map[string][]json.RawMessage{}}
}
func (c *wireCapture) request(raw []byte) {
	var request struct {
		ID     json.RawMessage
		Method string
	}
	if json.Unmarshal(raw, &request) != nil || request.Method != "tools/call" && request.Method != "tools/list" || len(request.ID) == 0 || bytes.Equal(request.ID, []byte("null")) {
		return
	}
	key, ok := wireID(request.ID)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pending) < 128 {
		c.pending[key] = request.Method
	}
}
func (c *wireCapture) response(raw []byte) {
	var response struct {
		ID     json.RawMessage
		Result json.RawMessage
		Error  json.RawMessage
	}
	if len(raw) > FrameLimit || json.Unmarshal(raw, &response) != nil || len(response.Result) == 0 || len(response.Error) > 0 && !bytes.Equal(response.Error, []byte("null")) {
		return
	}
	key, ok := wireID(response.ID)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	method, exists := c.pending[key]
	if !exists {
		return
	}
	delete(c.pending, key)
	if c.bytes+len(response.Result) > 2*FrameLimit {
		return
	}
	c.results[method] = append(c.results[method], bytes.Clone(response.Result))
	c.bytes += len(response.Result)
}

func wireID(raw json.RawMessage) (string, bool) {
	if len(raw) > 0 && raw[0] == '"' {
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return "", false
		}
		return "string:" + value, true
	}
	var number json.Number
	if json.Unmarshal(raw, &number) != nil {
		return "", false
	}
	value, err := number.Int64()
	if err != nil {
		return "", false
	}
	return "number:" + strconv.FormatInt(value, 10), true
}
func (c *wireCapture) take(method string) (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	queue := c.results[method]
	if len(queue) == 0 {
		return nil, false
	}
	value := queue[0]
	c.results[method] = queue[1:]
	c.bytes -= len(value)
	return value, true
}

// jsonFrames finds complete objects incrementally without repeatedly parsing
// growing prefixes. JSON validation runs once on a completed bounded frame.
type jsonFrames struct {
	buffer                   []byte
	depth                    int
	quoted, escaped, discard bool
	emit                     func([]byte)
}

func (s *jsonFrames) feed(data []byte) {
	for _, value := range data {
		if s.depth == 0 {
			if value != '{' {
				continue
			}
			s.depth = 1
			s.buffer = append(s.buffer[:0], value)
			s.quoted = false
			s.escaped = false
			s.discard = false
			continue
		}
		if len(s.buffer) < FrameLimit && !s.discard {
			s.buffer = append(s.buffer, value)
		} else {
			s.discard = true
			s.buffer = nil
		}
		if s.quoted {
			if s.escaped {
				s.escaped = false
			} else if value == '\\' {
				s.escaped = true
			} else if value == '"' {
				s.quoted = false
			}
			continue
		}
		switch value {
		case '"':
			s.quoted = true
		case '{', '[':
			s.depth++
		case '}', ']':
			s.depth--
		}
		if s.depth == 0 && !s.discard {
			s.emit(s.buffer)
			s.buffer = s.buffer[:0]
		}
	}
}
