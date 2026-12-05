package videoresult

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/resources"
)

func uniqueJSON(raw []byte) error {
	if !utf8.Valid(raw) {
		return problem("staging_record_invalid")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		if depth > 16 {
			return problem("staging_record_invalid")
		}
		token, e := d.Token()
		if e != nil {
			return e
		}
		delimiter, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delimiter {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				key, e := d.Token()
				if e != nil {
					return e
				}
				s, ok := key.(string)
				if !ok || seen[s] {
					return problem("staging_record_invalid")
				}
				seen[s] = true
				if e = value(depth + 1); e != nil {
					return e
				}
			}
			_, e = d.Token()
			return e
		case '[':
			for d.More() {
				if e = value(depth + 1); e != nil {
					return e
				}
			}
			_, e = d.Token()
			return e
		default:
			return problem("staging_record_invalid")
		}
	}
	if value(0) != nil {
		return problem("staging_record_invalid")
	}
	if _, e := d.Token(); e != io.EOF {
		return problem("staging_record_invalid")
	}
	return nil
}

type boundedStagingWriter struct {
	file    *os.File
	written int64
}

func (w *boundedStagingWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > resources.MaxBytes-w.written {
		return 0, problem("result_size_limit")
	}
	n, e := w.file.Write(p)
	w.written += int64(n)
	return n, e
}
