// Package skillarchive validates portable owned Skill uploads independently of
// HTTP, credential storage and execution.
package skillarchive

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"
)

const MarkdownLimit = 256 << 10

var lineBreak = regexp.MustCompile("\\r\\n|[\\n\\r\\v\\f\\x1c-\\x1e\\x{0085}\\x{2028}\\x{2029}]")

func invalidMetadata() error {
	return fault.New(422, "invalid_skill_archive", "SKILL.md frontmatter 无效，name 和 description 必须是有效文本")
}

// Metadata uses a complete YAML parser, retaining the source safe_load typing
// rules for required strings rather than accepting a hand-written YAML subset.
func Metadata(content []byte) (name, description string, err error) {
	if len(content) > MarkdownLimit || !utf8.Valid(content) {
		return "", "", invalidMetadata()
	}
	lines := lineBreak.Split(string(content), -1)
	if len(lines) == 0 || textutil.Trim(lines[0]) != "---" {
		return "", "", invalidMetadata()
	}
	closing := 0
	for i := 1; i < len(lines); i++ {
		if textutil.Trim(lines[i]) == "---" {
			closing = i
			break
		}
	}
	if closing == 0 {
		return "", "", invalidMetadata()
	}
	var node yaml.Node
	opts := []yaml.Option{yaml.WithUniqueKeys(false), yaml.WithPlugin(loaderlimits.New(loaderlimits.DepthValue(128), loaderlimits.AliasValue(10000)))}
	if yaml.Load([]byte(strings.Join(lines[1:closing], "\n")), &node, opts...) != nil {
		return "", "", invalidMetadata()
	}
	if !sourceScalarTypes(&node) {
		return "", "", invalidMetadata()
	}
	var value any
	if node.Load(&value, opts...) != nil {
		return "", "", invalidMetadata()
	}
	var rawName, rawDescription any
	switch metadata := value.(type) {
	case map[string]any:
		rawName = metadata["name"]
		rawDescription = metadata["description"]
	case map[any]any:
		rawName = metadata["name"]
		rawDescription = metadata["description"]
	default:
		return "", "", invalidMetadata()
	}
	name, ok := rawName.(string)
	if !ok {
		return "", "", invalidMetadata()
	}
	description, ok = rawDescription.(string)
	if !ok {
		return "", "", invalidMetadata()
	}
	name = textutil.Trim(name)
	description = textutil.Trim(description)
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 120 || utf8.RuneCountInString(description) < 1 || utf8.RuneCountInString(description) > 4000 {
		return "", "", invalidMetadata()
	}
	return name, description, nil
}

func sourceScalarTypes(node *yaml.Node) bool {
	// Do not follow alias edges: anchors already occur in Content, and recursive
	// YAML must not make this compatibility pass recurse indefinitely.
	if node.Kind == yaml.ScalarNode {
		switch node.Tag {
		case "!!str", "!!null", "!!bool", "!!int", "!!float", "!!binary", "!!timestamp", "!!merge":
		default:
			return false
		}
		if node.Style == 0 {
			tag, err := sourceTag(node.Value)
			if err != nil {
				return false
			}
			if tag == "!!value" || tag == "!!yaml" {
				return false
			}
			if tag != node.Tag {
				node.Tag = tag
				switch tag {
				case "!!bool":
					node.Value = "true"
				case "!!int":
					node.Value = "0"
				case "!!float":
					node.Value = "0.0"
				}
			}
		}
		if node.Tag == "!!bool" {
			switch node.Value {
			case "yes", "Yes", "YES", "on", "On", "ON":
				node.Value = "true"
			case "no", "No", "NO", "off", "Off", "OFF":
				node.Value = "false"
			}
		}
		// Only required text is returned. Legacy base-60 scalars remain typed
		// non-text values; the YAML 1.2 constructor cannot parse their spelling.
		if strings.Contains(node.Value, ":") && (node.Tag == "!!int" || node.Tag == "!!float") {
			tag, err := sourceTag(node.Value)
			if err != nil || tag != node.Tag {
				return false
			}
			if tag == "!!int" {
				node.Value = "0"
			} else {
				node.Value = "0.0"
			}
		}

	} else if node.Kind == yaml.MappingNode || node.Kind == yaml.SequenceNode {
		switch node.Tag {
		case "!!map", "!!seq", "!!set", "!!omap", "!!pairs":
		default:
			return false
		}
		if node.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(node.Content); i += 2 {
				key, value := node.Content[i], node.Content[i+1]
				if key.Kind == yaml.ScalarNode && key.Style == 0 && key.Value == "=" {
					// safe_load treats the special value tag as text only in keys.
					key.Tag = "!!str"
					key.Style = yaml.TaggedStyle
				}
				if key.Tag == "!!merge" && value.Kind == yaml.SequenceNode {
					// The actual source safe_load uses the last source in a merge
					// sequence; explicit mapping fields still override merged fields.
					slices.Reverse(value.Content)
				}
			}
		}
	}
	for _, child := range node.Content {
		if !sourceScalarTypes(child) {
			return false
		}
	}
	return true
}
