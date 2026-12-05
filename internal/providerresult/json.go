package providerresult

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// This tokenizer never calls json.Decoder.Token for a media string: that API
// buffers an entire JSON string before yielding it. Only metadata is allocated.
type inlineJSON struct {
	ctx             context.Context
	r               *bufio.Reader
	sink            InlineSink
	metadata, media int64
	candidates      int
	arrays          []string
}

func ReadObject(ctx context.Context, input io.Reader, sink InlineSink, urlArrays ...string) (result map[string]any, returned error) {
	defer func() {
		if returned != nil {
			if _, ok := returned.(*Error); !ok {
				if returned == io.EOF {
					returned = failure("response_invalid")
				} else {
					returned = failure("response_interrupted")
				}
			}
		}
	}()
	p := &inlineJSON{ctx: ctx, r: bufio.NewReaderSize(input, 64<<10), sink: sink, arrays: urlArrays}
	v, e := p.value(0, nil)
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, failure("response_invalid")
	}
	if e = p.space(); e != nil && e != io.EOF {
		if f, ok := e.(*Error); ok && f.Code != "response_interrupted" {
			return nil, e
		}
		// A complete JSON value received before a transport failure is still a
		// positive private observation, accompanied by an unconfirmed error.
		return m, e
	}
	if _, e = p.r.Peek(1); e == nil {
		return nil, failure("response_invalid")
	}
	if e != io.EOF {
		return m, e
	}
	return m, nil
}
func (p *inlineJSON) count(n int64) error {
	p.metadata += n
	if p.metadata > 2<<20 {
		return failure("response_metadata_limit")
	}
	return nil
}
func (p *inlineJSON) byte(metadata bool) (byte, error) {
	if p.ctx.Err() != nil {
		return 0, failure("response_interrupted")
	}
	b, e := p.r.ReadByte()
	if e == nil && metadata {
		e = p.count(1)
	}
	return b, e
}
func (p *inlineJSON) space() error {
	for {
		b, e := p.r.Peek(1)
		if e != nil {
			return e
		}
		if !strings.ContainsRune(" \t\r\n", rune(b[0])) {
			return nil
		}
		if _, e = p.byte(true); e != nil {
			return e
		}
	}
}
func (p *inlineJSON) expect(want byte) error {
	b, e := p.byte(true)
	if e != nil {
		return e
	}
	if b != want {
		return failure("response_invalid")
	}
	return nil
}
func (p *inlineJSON) value(depth int, path []string) (any, error) {
	if depth > 32 {
		return nil, failure("response_depth")
	}
	if e := p.space(); e != nil {
		return nil, e
	}
	b, e := p.r.Peek(1)
	if e != nil {
		return nil, e
	}
	switch b[0] {
	case '{':
		p.expect('{')
		m := map[string]any{}
		if e = p.space(); e != nil {
			return nil, e
		}
		if b, _ := p.r.Peek(1); len(b) > 0 && b[0] == '}' {
			return m, p.expect('}')
		}
		for {
			if e = p.space(); e != nil {
				return nil, e
			}
			k, e := p.string(false)
			if e != nil {
				return nil, e
			}
			key, ok := k.(string)
			if !ok {
				return nil, failure("response_invalid")
			}
			if _, ok = m[key]; ok {
				return nil, failure("response_duplicate")
			}
			if e = p.space(); e != nil {
				return nil, e
			}
			if e = p.expect(':'); e != nil {
				return nil, e
			}
			v, e := p.value(depth+1, append(append([]string(nil), path...), key))
			if e != nil {
				return nil, e
			}
			m[key] = v
			if e = p.space(); e != nil {
				return nil, e
			}
			end, e := p.byte(true)
			if e != nil {
				return nil, e
			}
			if end == '}' {
				return m, nil
			}
			if end != ',' {
				return nil, failure("response_invalid")
			}
		}
	case '[':
		p.expect('[')
		a := []any{}
		if e = p.space(); e != nil {
			return nil, e
		}
		if b, _ := p.r.Peek(1); len(b) > 0 && b[0] == ']' {
			return a, p.expect(']')
		}
		for {
			v, e := p.value(depth+1, append(append([]string(nil), path...), "[]"))
			if e != nil {
				return nil, e
			}
			a = append(a, v)
			if e = p.space(); e != nil {
				return nil, e
			}
			end, e := p.byte(true)
			if e != nil {
				return nil, e
			}
			if end == ']' {
				return a, nil
			}
			if end != ',' {
				return nil, failure("response_invalid")
			}
		}
	case '"':
		candidate := len(path) >= 3 && path[len(path)-1] == "url" && path[len(path)-2] == "[]" && p.sink != nil && contains(path[len(path)-3], p.arrays...)
		return p.string(candidate)
	default:
		var raw bytes.Buffer
		for {
			b, e := p.r.Peek(1)
			if e == io.EOF {
				break
			}
			if e != nil {
				return nil, e
			}
			if strings.ContainsRune(" \t\r\n,]}", rune(b[0])) {
				break
			}
			ch, e := p.byte(true)
			if e != nil {
				return nil, e
			}
			if raw.Len() > 2<<20 {
				return nil, failure("response_metadata_limit")
			}
			raw.WriteByte(ch)
		}
		var out any
		d := json.NewDecoder(bytes.NewReader(raw.Bytes()))
		d.UseNumber()
		if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF {
			return nil, failure("response_invalid")
		}
		return out, nil
	}
}
func (p *inlineJSON) string(candidate bool) (any, error) {
	if e := p.expect('"'); e != nil {
		return nil, e
	}
	s := &unescapedString{p: p}
	prefix := make([]byte, 5)
	n, e := io.ReadFull(s, prefix)
	prefix = prefix[:n]
	if e != nil && e != io.EOF && e != io.ErrUnexpectedEOF {
		return nil, e
	}
	if candidate && string(prefix) == "data:" {
		p.candidates++
		if p.candidates > 16 {
			return nil, failure("inline_candidate_limit")
		}
		reader := &inlineBudgetReader{input: io.MultiReader(bytes.NewReader(prefix), s), parser: p, header: true}
		retained, err := p.sink.RetainInline(p.ctx, reader)
		if reader.err != nil {
			return nil, reader.err
		}
		// No caller may stop early and silently accept a truncated JSON string.
		if !s.done {
			return nil, failure("inline_retention_incomplete")
		}
		if retained == nil {
			return nil, failure("inline_retention_unavailable")
		}
		return &inlineValue{retention: retained, err: err}, nil
	}
	var out bytes.Buffer
	out.Write(prefix)
	buf := make([]byte, 4096)
	for {
		n, e := s.Read(buf)
		if n > 0 {
			if out.Len()+n > 2<<20 || candidate && out.Len()+n > 16384 {
				return nil, failure("response_string_limit")
			}
			out.Write(buf[:n])
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
	}
	if e = p.count(s.raw); e != nil {
		return nil, e
	}
	return out.String(), nil
}

// Budgets count unescaped payload bytes, not JSON's potentially six-byte \u
// spelling. Header bytes are metadata. Enforce before exposing an over-budget
// chunk to the stager; retain whatever private prefix was already received.
type inlineBudgetReader struct {
	input  io.Reader
	parser *inlineJSON
	header bool
	err    error
}

func (r *inlineBudgetReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	n, e := r.input.Read(p)
	headerBytes := 0
	if r.header {
		if i := bytes.IndexByte(p[:n], ','); i >= 0 {
			headerBytes = i + 1
			r.header = false
		} else {
			headerBytes = n
		}
	}
	if err := r.parser.count(int64(headerBytes)); err != nil {
		r.err = err
		return 0, err
	}
	r.parser.media += int64(n - headerBytes)
	if r.parser.media > 700<<20 {
		r.err = failure("inline_stream_limit")
		return 0, r.err
	}
	return n, e
}

type unescapedString struct {
	p            *inlineJSON
	pending      []byte
	done         bool
	raw, decoded int64
	scratch      [4]byte
}

func (s *unescapedString) next() (byte, error) {
	b, e := s.p.byte(false)
	if e == nil {
		s.raw++
	}
	return b, e
}
func (s *unescapedString) unit() (uint16, error) {
	var raw [4]byte
	for i := range raw {
		b, e := s.next()
		if e != nil {
			return 0, e
		}
		raw[i] = b
	}
	v, e := strconv.ParseUint(string(raw[:]), 16, 16)
	return uint16(v), e
}
func (s *unescapedString) Read(out []byte) (int, error) {
	n := 0
	for n < len(out) {
		if len(s.pending) > 0 {
			copied := copy(out[n:], s.pending)
			n += copied
			s.pending = s.pending[copied:]
			continue
		}
		if s.done {
			if n > 0 {
				return n, nil
			}
			return 0, io.EOF
		}
		// Copy ordinary ASCII in bounded runs. No allocation or context lock per
		// base64 character, including hundreds of MiB responses.
		if s.p.r.Buffered() == 0 {
			if _, e := s.p.r.Peek(1); e != nil {
				return n, e
			}
		}
		block, _ := s.p.r.Peek(s.p.r.Buffered())
		limit := min(len(block), len(out)-n)
		plain := 0
		for plain < limit {
			b := block[plain]
			if b < ' ' || b >= utf8.RuneSelf || b == '"' || b == '\\' {
				break
			}
			plain++
		}
		if plain > 0 {
			if s.p.ctx.Err() != nil {
				return n, failure("response_interrupted")
			}
			copy(out[n:], block[:plain])
			s.p.r.Discard(plain)
			n += plain
			s.raw += int64(plain)
			s.decoded += int64(plain)
			if s.decoded > (350<<20)+(2<<20) {
				return n, failure("inline_stream_limit")
			}
			continue
		}
		b, e := s.next()
		if e != nil {
			return n, e
		}
		if b == '"' {
			s.done = true
			continue
		}
		if b < 0x20 {
			return n, failure("response_invalid")
		}
		if b == '\\' {
			b, e = s.next()
			if e != nil {
				return n, e
			}
			switch b {
			case '"', '\\', '/':
				s.scratch[0] = b
				s.pending = s.scratch[:1]
			case 'b':
				s.scratch[0] = '\b'
				s.pending = s.scratch[:1]
			case 'f':
				s.scratch[0] = '\f'
				s.pending = s.scratch[:1]
			case 'n':
				s.scratch[0] = '\n'
				s.pending = s.scratch[:1]
			case 'r':
				s.scratch[0] = '\r'
				s.pending = s.scratch[:1]
			case 't':
				s.scratch[0] = '\t'
				s.pending = s.scratch[:1]
			case 'u':
				u, e := s.unit()
				if e != nil {
					return n, failure("response_invalid")
				}
				r := rune(u)
				if utf16.IsSurrogate(r) {
					a, e := s.next()
					if e != nil || a != '\\' {
						return n, failure("response_invalid")
					}
					a, e = s.next()
					if e != nil || a != 'u' {
						return n, failure("response_invalid")
					}
					v, e := s.unit()
					if e != nil {
						return n, failure("response_invalid")
					}
					r = utf16.DecodeRune(r, rune(v))
					if r == utf8.RuneError {
						return n, failure("response_invalid")
					}
				}
				count := utf8.EncodeRune(s.scratch[:], r)
				s.pending = s.scratch[:count]
			default:
				return n, failure("response_invalid")
			}
		} else if b >= utf8.RuneSelf {
			var raw [4]byte
			raw[0] = b
			count := 2
			if b >= 0xe0 {
				count = 3
			}
			if b >= 0xf0 {
				count = 4
			}
			for i := 1; i < count; i++ {
				raw[i], e = s.next()
				if e != nil {
					return n, e
				}
			}
			if !utf8.Valid(raw[:count]) {
				return n, failure("response_invalid")
			}
			copy(s.scratch[:], raw[:count])
			s.pending = s.scratch[:count]
		} else {
			s.scratch[0] = b
			s.pending = s.scratch[:1]
		}
		s.decoded += int64(len(s.pending))
		if s.decoded > (350<<20)+(2<<20) {
			return n, failure("inline_stream_limit")
		}
	}
	return n, nil
}
