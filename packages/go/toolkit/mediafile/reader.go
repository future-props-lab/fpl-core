package mediafile

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"io"
	"unicode/utf8"
)

var errContent = errors.New("invalid file content")

// ValidateReader checks immutable, exact-size media/font/PDF/text/JSON inputs
// without buffering their whole body. It preserves the caller's file offset.
// The caller must bind the exact original bytes with its own streamed digest.
// Transforming SVG and archive/GLB formats still require Validate.
func ValidateReader(ctx context.Context, filename, declared string, source io.ReaderAt, size, maxBytes int64) (Info, error) {
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	bad := func() (Info, error) {
		return Info{}, fault.New(422, "invalid_file_content", "文件内容或内部结构无效")
	}
	if size <= 0 || size > maxBytes {
		info, err := headerInfo(filename, declared, nil, size, maxBytes)
		return info, err
	}
	if source == nil {
		return bad()
	}
	head := make([]byte, min(size, 512))
	if n, err := source.ReadAt(head, 0); n != len(head) || (err != nil && err != io.EOF) {
		return bad()
	}
	info, err := headerInfo(filename, declared, head, size, maxBytes)
	if err != nil {
		return Info{}, err
	}
	switch info.Extension {
	case ".svg", ".glb", ".zip", ".docx", ".xlsx", ".pptx":
		return Info{}, fault.New(422, "complete_file_validation_required", "该格式需要完整文件校验")
	}
	if size > int64(len(head)) {
		var last [1]byte
		if n, err := source.ReadAt(last[:], size-1); n != len(last) || (err != nil && err != io.EOF) {
			return bad()
		}
	}
	switch info.Extension {
	case ".txt", ".md", ".csv":
		input := runeInput{ctx: ctx, reader: bufio.NewReaderSize(io.NewSectionReader(source, 0, size), 32<<10)}
		for {
			r, err := input.next()
			if err == io.EOF {
				break
			}
			if err != nil || r == 0 {
				if ctx.Err() != nil {
					return Info{}, ctx.Err()
				}
				return bad()
			}
		}
	case ".json":
		offset := int64(0)
		if bytes.HasPrefix(head, []byte{0xef, 0xbb, 0xbf}) {
			offset = 3
		}
		input := runeInput{ctx: ctx, reader: bufio.NewReaderSize(io.NewSectionReader(source, offset, size-offset), 32<<10)}
		if err := jsonStream(&input); err != nil {
			if ctx.Err() != nil {
				return Info{}, ctx.Err()
			}
			return bad()
		}
	}
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	return info, nil
}

type runeInput struct {
	ctx    context.Context
	reader *bufio.Reader
	count  uint64
}

func (i *runeInput) next() (rune, error) {
	if i.count%(32<<10) == 0 {
		if err := i.ctx.Err(); err != nil {
			return 0, err
		}
	}
	i.count++
	r, size, err := i.reader.ReadRune()
	if err != nil {
		return 0, err
	}
	if r == utf8.RuneError && size == 1 {
		return 0, errContent
	}
	return r, nil
}
func (i *runeInput) space() (rune, error) {
	for {
		r, err := i.next()
		if err != nil {
			return 0, err
		}
		if r != ' ' && r != '\n' && r != '\r' && r != '\t' {
			return r, nil
		}
	}
}
func (i *runeInput) string() error {
	for {
		r, err := i.next()
		if err != nil {
			return err
		}
		if r == '"' {
			return nil
		}
		if r < 0x20 {
			return errContent
		}
		if r != '\\' {
			continue
		}
		r, err = i.next()
		if err != nil {
			return err
		}
		switch r {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		case 'u':
			for range 4 {
				r, err = i.next()
				if err != nil {
					return err
				}
				if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
					return errContent
				}
			}
		default:
			return errContent
		}
	}
}
func digit(r rune) bool { return r >= '0' && r <= '9' }
func (i *runeInput) number(first rune) error {
	r, err := first, error(nil)
	if r == '-' {
		r, err = i.next()
		if err != nil || !digit(r) {
			return errContent
		}
	}
	if r == '0' {
		r, err = i.next()
	} else {
		if r < '1' || r > '9' {
			return errContent
		}
		for {
			r, err = i.next()
			if err != nil || !digit(r) {
				break
			}
		}
	}
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return err
	}
	if r == '.' {
		r, err = i.next()
		if err != nil || !digit(r) {
			return errContent
		}
		for {
			r, err = i.next()
			if err != nil || !digit(r) {
				break
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if r == 'e' || r == 'E' {
		r, err = i.next()
		if err != nil {
			return errContent
		}
		if r == '+' || r == '-' {
			r, err = i.next()
		}
		if err != nil || !digit(r) {
			return errContent
		}
		for {
			r, err = i.next()
			if err != nil || !digit(r) {
				break
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return i.reader.UnreadRune()
}

type jsonState uint8

const (
	rootValue jsonState = iota
	rootDone
	objectFirst
	objectKey
	objectColon
	objectValue
	objectEnd
	arrayFirst
	arrayValue
	arrayEnd
)

func jsonStream(input *runeInput) error {
	stack := []jsonState{rootValue}
	for {
		r, err := input.space()
		if err == io.EOF {
			if len(stack) == 1 && stack[0] == rootDone {
				return nil
			}
			return errContent
		}
		if err != nil {
			return err
		}
		top := len(stack) - 1
		switch stack[top] {
		case rootValue, objectValue, arrayFirst, arrayValue:
			if stack[top] == arrayFirst && r == ']' {
				stack = stack[:top]
				continue
			}
			switch stack[top] {
			case rootValue:
				stack[top] = rootDone
			case objectValue:
				stack[top] = objectEnd
			default:
				stack[top] = arrayEnd
			}
			switch r {
			case '{':
				stack = append(stack, objectFirst)
			case '[':
				stack = append(stack, arrayFirst)
			case '"':
				if err := input.string(); err != nil {
					return err
				}
			case 't', 'f', 'n':
				tail := "ull"
				if r == 't' {
					tail = "rue"
				} else if r == 'f' {
					tail = "alse"
				}
				for _, expected := range tail {
					actual, err := input.next()
					if err != nil || actual != expected {
						return errContent
					}
				}
			default:
				if r != '-' && !digit(r) {
					return errContent
				}
				if err := input.number(r); err != nil {
					return err
				}
			}
			if len(stack) > 10001 {
				return errContent
			}
		case objectFirst, objectKey:
			if stack[top] == objectFirst && r == '}' {
				stack = stack[:top]
				continue
			}
			if r != '"' {
				return errContent
			}
			if err := input.string(); err != nil {
				return err
			}
			stack[top] = objectColon
		case objectColon:
			if r != ':' {
				return errContent
			}
			stack[top] = objectValue
		case objectEnd:
			if r == '}' {
				stack = stack[:top]
			} else if r == ',' {
				stack[top] = objectKey
			} else {
				return errContent
			}
		case arrayEnd:
			if r == ']' {
				stack = stack[:top]
			} else if r == ',' {
				stack[top] = arrayValue
			} else {
				return errContent
			}
		default:
			return errContent
		}
	}
}
