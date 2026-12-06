package mediafile

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// ValidatePreservedOriginalReader is the explicit historical-original policy.
// Safe SVG need not already use our serializer's whitespace, attribute order or
// colour spelling. Validate every original token, retaining all original bytes.
// Ordinary uploads continue to use Validate/ValidateOriginalReader.
func ValidatePreservedOriginalReader(ctx context.Context, filename, declared string, source io.ReaderAt, size, maxBytes int64) (Info, error) {
	info, err := ValidateOriginalReader(ctx, filename, declared, source, size, maxBytes)
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Code != "original_normalization_required" {
		return info, err
	}
	raw, err := io.ReadAll(io.NewSectionReader(originalReaderAt{ctx, source}, 0, size))
	if err != nil {
		return Info{}, err
	}
	info, err = headerInfo(filename, declared, raw[:min(len(raw), 512)], size, maxBytes)
	if err != nil || info.Extension != ".svg" {
		return Info{}, problem
	}
	// NormalizeSVG rejects unsupported elements, event handlers, external URLs,
	// DTD/entities, bad namespaces and cyclic/oversized references. It never lends
	// authority to the normalized bytes here. Reject style overrides as well so
	// no original unsafe attribute/declaration can disappear before validation.
	root, nodes, err := parseSVG(string(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
	if err != nil || root == nil {
		return Info{}, err
	}
	for _, node := range nodes {
		seen := map[string]bool{}
		for _, entry := range strings.Split(node.attrs["style"], ";") {
			if strings.TrimSpace(entry) == "" {
				continue
			}
			key, _, ok := strings.Cut(entry, ":")
			key = strings.TrimSpace(key)
			if !ok || seen[key] {
				return Info{}, svgError("归档 SVG 样式重复或无效")
			}
			if _, overrides := node.attrs[key]; overrides {
				return Info{}, svgError("归档 SVG 样式覆盖属性")
			}
			seen[key] = true
		}
	}
	if _, err = NormalizeSVG(string(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))); err != nil {
		return Info{}, err
	}
	return info, ctx.Err()
}
