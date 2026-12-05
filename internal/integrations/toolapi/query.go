package toolapi

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

func queryString(value object) (string, error) {
	parts := []string{}
	size := 0
	for _, item := range value {
		values, ok := item.value.([]any)
		if !ok {
			values = []any{item.value}
		}
		for _, value := range values {
			var text string
			var err error
			switch v := value.(type) {
			case nil:
				text = ""
			case bool:
				if v {
					text = "true"
				} else {
					text = "false"
				}
			case string:
				text = v
			default:
				text, err = representation(value)
			}
			if err != nil {
				return "", err
			}
			part := url.QueryEscape(item.key) + "=" + url.QueryEscape(text)
			size += len(part) + 1
			if size > 1<<20 {
				return "", fmt.Errorf("展开后的查询超过限制")
			}
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "&"), nil
}

func representation(value any) (string, error) {
	var out strings.Builder
	if err := writeRepresentation(&out, value); err != nil {
		return "", err
	}
	return out.String(), nil
}

func writeRepresentation(out *strings.Builder, value any) error {
	if out.Len() > 1<<20 {
		return fmt.Errorf("展开后的查询超过限制")
	}
	switch v := value.(type) {
	case object:
		out.WriteByte('{')
		for i, item := range v {
			if i > 0 {
				out.WriteString(", ")
			}
			out.WriteString(quote(item.key))
			out.WriteString(": ")
			if err := writeRepresentation(out, item.value); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	case []any:
		out.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				out.WriteString(", ")
			}
			if err := writeRepresentation(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case string:
		out.WriteString(quote(v))
	default:
		text, err := scalar(value)
		if err != nil {
			return err
		}
		out.WriteString(text)
	}
	if out.Len() > 1<<20 {
		return fmt.Errorf("展开后的查询超过限制")
	}
	return nil
}

func quote(value string) string {
	delimiter := '\''
	if strings.ContainsRune(value, '\'') && !strings.ContainsRune(value, '"') {
		delimiter = '"'
	}
	var out strings.Builder
	out.WriteRune(delimiter)
	for _, r := range value {
		switch r {
		case delimiter, '\\':
			out.WriteRune('\\')
			out.WriteRune(r)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if !unicode.IsPrint(r) || (unicode.IsSpace(r) && r != ' ') {
				switch {
				case r < 256:
					fmt.Fprintf(&out, `\x%02x`, r)
				case r < 65536:
					fmt.Fprintf(&out, `\u%04x`, r)
				default:
					fmt.Fprintf(&out, `\U%08x`, r)
				}
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteRune(delimiter)
	return out.String()
}
