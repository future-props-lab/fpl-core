package mediafile

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const svgNamespace = "http://www.w3.org/2000/svg"

//go:embed svg-allowlist.json
var svgAllowlistJSON []byte

//go:embed css-colors.json
var cssColorsJSON []byte
var svgAllowlist = func() map[string][]string {
	var v map[string][]string
	if err := json.Unmarshal(svgAllowlistJSON, &v); err != nil {
		panic(err)
	}
	return v
}()
var cssColors = func() map[string]string {
	var v map[string]string
	if err := json.Unmarshal(cssColorsJSON, &v); err != nil {
		panic(err)
	}
	return v
}()
var safeSVGID = regexp.MustCompile(`^[\p{L}\p{N}_.-]+$`)
var svgURL = regexp.MustCompile(`^url\(\s*#([\p{L}\p{N}_.-]+)\s*\)$`)
var forbiddenSVG = regexp.MustCompile(`(?i)[\\<>@]|javascript:|data:`)

type svgNode struct {
	tag        string
	attrs      map[string]string
	content    []any
	children   []*svgNode
	references []string
}
type SVG struct {
	SVG        string  `json:"svg"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	Monochrome bool    `json:"monochrome"`
}

func svgError(message string) error { return fault.New(422, "invalid_svg", message) }
func parseSVG(source string) (*svgNode, []*svgNode, error) {
	decoder := xml.NewDecoder(strings.NewReader(source))
	var stack []*svgNode
	var root *svgNode
	nodes := []*svgNode{}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, svgError("SVG XML 无效，不允许 DTD 或实体")
		}
		switch token := token.(type) {
		case xml.Directive:
			return nil, nil, svgError("SVG 不允许 DTD 或实体")
		case xml.ProcInst:
			if token.Target != "xml" || root != nil {
				return nil, nil, svgError("SVG 不允许处理指令")
			}
		case xml.StartElement:
			if token.Name.Space != "" && token.Name.Space != svgNamespace {
				return nil, nil, svgError("SVG 包含外部命名空间元素")
			}
			if !slices.Contains(svgAllowlist["tags"], token.Name.Local) {
				return nil, nil, svgError("SVG 包含不支持的元素；文字请先转路径")
			}
			if len(stack) > 64 || len(nodes) >= 3000 {
				return nil, nil, svgError("SVG 嵌套过深或节点超过 3000")
			}
			node := &svgNode{tag: token.Name.Local, attrs: map[string]string{}}
			for _, attr := range token.Attr {
				if attr.Name.Local == "xmlns" || attr.Name.Space == "xmlns" {
					continue
				}
				if attr.Name.Space != "" && attr.Name.Space != "http://www.w3.org/1999/xlink" {
					return nil, nil, svgError("SVG 包含不支持的命名空间属性")
				}
				if _, ok := node.attrs[attr.Name.Local]; ok {
					return nil, nil, svgError("SVG 属性重复")
				}
				node.attrs[attr.Name.Local] = attr.Value
			}
			if len(stack) == 0 {
				if root != nil || node.tag != "svg" {
					return nil, nil, svgError("文件必须只有一个 SVG 根元素")
				}
				root = node
			} else {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, node)
				parent.content = append(parent.content, node)
			}
			nodes = append(nodes, node)
			stack = append(stack, node)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, nil, svgError("SVG XML 无效")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 {
				if strings.TrimSpace(string(token)) != "" {
					return nil, nil, svgError("SVG 根元素之外包含文本")
				}
			} else {
				node := stack[len(stack)-1]
				node.content = append(node.content, string(token))
			}
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, nil, svgError("SVG XML 无效")
	}
	return root, nodes, nil
}
func NormalizeSVG(source string) (SVG, error) {
	var result SVG
	if len(source) > 2<<20 {
		return result, svgError("SVG 不能超过 2 MiB")
	}
	root, nodes, err := parseSVG(source)
	if err != nil {
		return result, err
	}
	ids := map[string]*svgNode{}
	colors := map[string]bool{}
	pathSize := 0
	gradients := false
	var visit func(*svgNode, string, string, string) error
	visit = func(node *svgNode, inheritedFill, inheritedStroke, inheritedColor string) error {
		style := node.attrs["style"]
		delete(node.attrs, "style")
		for _, entry := range strings.Split(style, ";") {
			if strings.TrimSpace(entry) == "" {
				continue
			}
			key, value, ok := strings.Cut(entry, ":")
			key = strings.TrimSpace(key)
			if !ok || !slices.Contains(svgAllowlist["style"], key) {
				return svgError("SVG 包含不支持的样式")
			}
			node.attrs[key] = strings.TrimSpace(value)
		}
		for key, value := range node.attrs {
			if !slices.Contains(svgAllowlist["attrs"], key) || forbiddenSVG.MatchString(value) || len(value) > 100000 {
				return svgError("SVG 包含不支持或过长的属性")
			}
			if key == "d" || key == "points" {
				pathSize += len(value)
			}
			if key == "id" {
				if !safeSVGID.MatchString(value) || ids[value] != nil {
					return svgError("SVG ID 无效或重复")
				}
				ids[value] = node
			}
			if key == "href" {
				if !strings.HasPrefix(value, "#") || !safeSVGID.MatchString(strings.TrimPrefix(value, "#")) {
					return svgError("SVG 不允许引用外部资源")
				}
				node.references = append(node.references, value[1:])
			}
			if strings.Contains(strings.ToLower(value), "url") {
				match := svgURL.FindStringSubmatch(value)
				if match == nil || !slices.Contains([]string{"fill", "stroke", "clip-path", "mask"}, key) {
					return svgError("SVG 仅允许内部资源引用")
				}
				node.references = append(node.references, match[1])
			}
			if slices.Contains([]string{"fill", "stroke", "color", "stop-color"}, key) && !strings.HasPrefix(value, "url(") && !slices.Contains([]string{"none", "currentColor", "inherit"}, value) {
				color, err := rgb(value)
				if err != nil {
					return svgError("SVG 颜色无效；透明度请使用 opacity")
				}
				node.attrs[key] = color
			}
		}
		if node.tag == "linearGradient" || node.tag == "radialGradient" || node.tag == "mask" {
			gradients = true
		}
		fill, stroke, color := inheritedFill, inheritedStroke, inheritedColor
		if v, ok := node.attrs["fill"]; ok && v != "inherit" {
			fill = v
		}
		if v, ok := node.attrs["stroke"]; ok && v != "inherit" {
			stroke = v
		}
		if v, ok := node.attrs["color"]; ok && v != "inherit" && v != "currentColor" {
			color = v
		}
		if slices.Contains([]string{"path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "use"}, node.tag) {
			for _, paint := range []string{fill, stroke} {
				if paint != "none" {
					if paint == "currentColor" {
						paint = color
					}
					colors[paint] = true
				}
			}
		}
		for _, child := range node.children {
			if err := visit(child, fill, stroke, color); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(root, "#000000", "none", "#000000"); err != nil {
		return result, err
	}
	if pathSize > 500000 {
		return result, svgError("SVG 路径过于复杂")
	}
	type expansion struct{ count, height int }
	expanded := map[*svgNode]expansion{}
	visiting := map[*svgNode]bool{}
	var expand func(*svgNode, int) (expansion, error)
	expand = func(node *svgNode, depth int) (expansion, error) {
		if visiting[node] || depth > 64 {
			return expansion{}, svgError("SVG 包含循环或过深引用")
		}
		if value, ok := expanded[node]; ok {
			if depth+value.height > 64 {
				return value, svgError("SVG 引用展开过深")
			}
			return value, nil
		}
		visiting[node] = true
		value := expansion{count: 1}
		children := slices.Clone(node.children)
		for _, target := range node.references {
			if ids[target] == nil {
				return value, svgError("SVG 内部引用不存在")
			}
			children = append(children, ids[target])
		}
		for _, child := range children {
			next, err := expand(child, depth+1)
			if err != nil {
				return value, err
			}
			value.count += next.count
			value.height = max(value.height, next.height+1)
			if value.count > 10000 {
				return value, svgError("SVG 引用展开后过于复杂")
			}
		}
		delete(visiting, node)
		expanded[node] = value
		return value, nil
	}
	// Validate every node, including unused definitions, as well as the root's expansion.
	for _, node := range nodes {
		if _, err := expand(node, 0); err != nil {
			return result, err
		}
	}
	var view []float64
	if value := root.attrs["viewBox"]; value != "" {
		parts := regexp.MustCompile(`[\s,]+`).Split(strings.TrimSpace(value), -1)
		if len(parts) != 4 {
			return result, svgError("SVG viewBox 无效")
		}
		for _, part := range parts {
			n, err := strconv.ParseFloat(part, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return result, svgError("SVG viewBox 无效")
			}
			view = append(view, n)
		}
		if view[2] <= 0 || view[3] <= 0 {
			return result, svgError("SVG viewBox 无效")
		}
	}
	dimension := func(key string, index int) (float64, error) {
		value := root.attrs[key]
		if value == "" && len(view) == 4 {
			return view[index], nil
		}
		return strconv.ParseFloat(strings.TrimSuffix(value, "px"), 64)
	}
	width, e1 := dimension("width", 2)
	height, e2 := dimension("height", 3)
	if e1 != nil || e2 != nil || math.IsNaN(width) || math.IsNaN(height) || math.IsInf(width, 0) || math.IsInf(height, 0) || width <= 0 || height <= 0 || width > 10000 || height > 10000 {
		return result, svgError("SVG 需要有效的 viewBox 或宽高（最大 10000）")
	}
	root.attrs["width"] = floatString(width)
	root.attrs["height"] = floatString(height)
	if len(view) == 0 {
		root.attrs["viewBox"] = "0 0 " + floatString(width) + " " + floatString(height)
	}
	var output bytes.Buffer
	encoder := xml.NewEncoder(&output)
	var write func(*svgNode) error
	write = func(node *svgNode) error {
		start := xml.StartElement{Name: xml.Name{Local: node.tag}}
		if node == root {
			start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: "xmlns"}, Value: svgNamespace})
		}
		keys := make([]string, 0, len(node.attrs))
		for key := range node.attrs {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: key}, Value: node.attrs[key]})
		}
		if err := encoder.EncodeToken(start); err != nil {
			return err
		}
		for _, content := range node.content {
			switch content := content.(type) {
			case string:
				if err := encoder.EncodeToken(xml.CharData(content)); err != nil {
					return err
				}
			case *svgNode:
				if err := write(content); err != nil {
					return err
				}
			}
		}
		return encoder.EncodeToken(start.End())
	}
	if err := write(root); err != nil {
		return result, err
	}
	if err := encoder.Flush(); err != nil {
		return result, err
	}
	return SVG{SVG: output.String(), Width: width, Height: height, Monochrome: !gradients && len(colors) == 1}, nil
}
func floatString(value float64) string {
	format := byte('f')
	absolute := math.Abs(value)
	if absolute != 0 && (absolute < 1e-4 || absolute >= 1e16) {
		format = 'e'
	}
	v := strconv.FormatFloat(value, format, -1, 64)
	if !strings.ContainsAny(v, ".eE") {
		v += ".0"
	}
	return v
}

var rgbInteger = regexp.MustCompile(`^rgb\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*\)$`)
var rgbPercent = regexp.MustCompile(`^rgb\(\s*(\d+)%\s*,\s*(\d+)%\s*,\s*(\d+)%\s*\)$`)
var rgbHue = regexp.MustCompile(`^(hsl|hsv|hsb)\(\s*(\d+\.?\d*)\s*,\s*(\d+\.?\d*)%\s*,\s*(\d+\.?\d*)%\s*\)$`)

func rgb(value string) (string, error) {
	value = strings.ToLower(value)
	if len(value) > 100 {
		return "", fmt.Errorf("color too long")
	}
	if known := cssColors[value]; known != "" {
		return known, nil
	}
	if strings.HasPrefix(value, "#") && (len(value) == 4 || len(value) == 7) {
		if _, err := strconv.ParseUint(value[1:], 16, 32); err != nil {
			return "", err
		}
		if len(value) == 4 {
			value = fmt.Sprintf("#%c%c%c%c%c%c", value[1], value[1], value[2], value[2], value[3], value[3])
		}
		return value, nil
	}
	for index, pattern := range []*regexp.Regexp{rgbInteger, rgbPercent} {
		if match := pattern.FindStringSubmatch(value); match != nil {
			channels := []int{}
			for _, v := range match[1:] {
				n, err := strconv.Atoi(v)
				if err != nil {
					return "", err
				}
				if index == 1 {
					n = int(float64(n)*255/100 + 0.5)
				}
				if n < 0 || n > 255 {
					return "", fmt.Errorf("color out of range")
				}
				channels = append(channels, n)
			}
			return fmt.Sprintf("#%02x%02x%02x", channels[0], channels[1], channels[2]), nil
		}
	}
	if match := rgbHue.FindStringSubmatch(value); match != nil {
		h, _ := strconv.ParseFloat(match[2], 64)
		s, _ := strconv.ParseFloat(match[3], 64)
		v, _ := strconv.ParseFloat(match[4], 64)
		if !isFinite(h) || !isFinite(s) || !isFinite(v) || s > 100 || v > 100 {
			return "", fmt.Errorf("color out of range")
		}
		h = math.Mod(h/360, 1)
		s /= 100
		v /= 100
		var r, g, b float64
		if match[1] == "hsl" {
			if s == 0 {
				r = v
				g = v
				b = v
			} else {
				m2 := v + s - v*s
				if v <= .5 {
					m2 = v * (1 + s)
				}
				m1 := 2*v - m2
				channel := func(h float64) float64 {
					h = math.Mod(h+1, 1)
					if h < 1.0/6 {
						return m1 + (m2-m1)*h*6
					}
					if h < .5 {
						return m2
					}
					if h < 2.0/3 {
						return m1 + (m2-m1)*(2.0/3-h)*6
					}
					return m1
				}
				r = channel(h + 1.0/3)
				g = channel(h)
				b = channel(h - 1.0/3)
			}
		} else {
			sector := int(h * 6)
			f := h*6 - float64(sector)
			p, q, t := v*(1-s), v*(1-s*f), v*(1-s*(1-f))
			switch sector % 6 {
			case 0:
				r, g, b = v, t, p
			case 1:
				r, g, b = q, v, p
			case 2:
				r, g, b = p, v, t
			case 3:
				r, g, b = p, q, v
			case 4:
				r, g, b = t, p, v
			case 5:
				r, g, b = v, p, q
			}
		}
		return fmt.Sprintf("#%02x%02x%02x", int(r*255+.5), int(g*255+.5), int(b*255+.5)), nil
	}
	return "", fmt.Errorf("unsupported color")
}
func isFinite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }
