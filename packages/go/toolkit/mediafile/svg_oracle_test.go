package mediafile

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Compare the XML tree rather than serializers' attribute order, namespace
// prefix choices or empty-element spelling. Text, paint and geometry remain.
func svgTree(t *testing.T, source string) []any {
	t.Helper()
	decoder := xml.NewDecoder(strings.NewReader(source))
	result := []any{}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			attrs := []string{}
			for _, a := range value.Attr {
				if a.Name.Local == "xmlns" || a.Name.Space == "xmlns" {
					continue
				}
				attrs = append(attrs, a.Name.Space+"|"+a.Name.Local+"="+a.Value)
			}
			slices.Sort(attrs)
			result = append(result, []any{"start", value.Name.Space, value.Name.Local, attrs})
		case xml.EndElement:
			result = append(result, []any{"end", value.Name.Space, value.Name.Local})
		case xml.CharData:
			result = append(result, []any{"text", string(value)})
		}
	}
	return result
}
func TestSVGSyntheticProviderOracle(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-svg.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name, Source string
			Valid        bool
			Expected     SVG
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			result, err := NormalizeSVG(c.Source)
			if c.Valid != (err == nil) {
				t.Fatalf("valid=%v error=%v", c.Valid, err)
			}
			if err != nil {
				return
			}
			if result.Width != c.Expected.Width || result.Height != c.Expected.Height || result.Monochrome != c.Expected.Monochrome {
				t.Fatalf("metadata got %+v expected %+v", result, c.Expected)
			}
			if !reflect.DeepEqual(svgTree(t, result.SVG), svgTree(t, c.Expected.SVG)) {
				t.Fatalf("normalized XML differs: %s expected %s", result.SVG, c.Expected.SVG)
			}
		})
	}
}
