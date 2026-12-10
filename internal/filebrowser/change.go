package filebrowser

import (
	"bytes"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"io"
	"strings"
	"unicode/utf8"
)

type Metadata struct {
	FolderID *string        `json:"folder_id"`
	Source   *string        `json:"source"`
	Metadata map[string]any `json:"metadata"`
}
type State struct {
	Folders []protocol.LibraryFolder `json:"folders"`
	Entries map[string]Metadata      `json:"entries"`
}
type Change struct {
	Entity, Action, ID string
	Name               *string
	ParentID           *string
	ParentSet          bool
	Expected           int64
}

func invalidChange() error { return fault.New(422, "validation", "文件变更请求无效") }
func validName(name string) (string, error) {
	name = textutil.Trim(name)
	if name == "" || utf8.RuneCountInString(name) > 240 || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
		return "", fault.New(422, "validation", "名称须为 1–240 个字符，不能包含路径分隔符")
	}
	return name, nil
}
func ParseChange(m protocol.LibraryMutation) (Change, error) {
	out := Change{Entity: m.Entity, Action: m.Action, ID: m.ID}
	if (m.Entity != "folders" && m.Entity != "entries") || (m.Action != "create" && m.Action != "patch" && m.Action != "remove") || (m.Entity == "entries" && m.Action == "create") || (m.Action != "create" && m.ID == "") {
		return out, invalidChange()
	}
	var fields map[string]json.RawMessage
	d := json.NewDecoder(bytes.NewReader(m.Input))
	if err := d.Decode(&fields); err != nil || fields == nil {
		return out, invalidChange()
	}
	if d.Decode(new(any)) != io.EOF {
		return out, invalidChange()
	}
	parentField := "parent_id"
	if m.Entity == "entries" {
		parentField = "folder_id"
	}
	for key, raw := range fields {
		if key == "expected_revision" && m.Action != "create" {
			var revision jsonio.Integer64
			if json.Unmarshal(raw, &revision) != nil || revision < 1 {
				return out, invalidChange()
			}
			out.Expected = int64(revision)
		} else if key == "name" && m.Action != "remove" {
			var name string
			if string(raw) == "null" || json.Unmarshal(raw, &name) != nil {
				return out, invalidChange()
			}
			value, err := validName(name)
			if err != nil {
				return out, err
			}
			out.Name = &value
		} else if key == parentField && m.Action != "remove" {
			out.ParentSet = true
			if string(raw) != "null" {
				var value string
				if json.Unmarshal(raw, &value) != nil || value == "" || len(value) > 200 {
					return out, invalidChange()
				}
				out.ParentID = &value
			}
		} else {
			return out, invalidChange()
		}
	}
	if m.Action == "create" && out.Name == nil || m.Action != "create" && out.Expected < 1 {
		return out, invalidChange()
	}
	return out, nil
}
