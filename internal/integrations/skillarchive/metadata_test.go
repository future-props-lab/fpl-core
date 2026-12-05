package skillarchive

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

//go:embed source-metadata.json
var sourceMetadata []byte

func TestMetadataMatchesActualSourceSafeLoadOutcomes(t *testing.T) {
	var cases []struct {
		Label             string
		Content           string
		Valid             bool
		Name, Description string
	}
	if err := json.Unmarshal(sourceMetadata, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		t.Run(test.Label, func(t *testing.T) {
			data, err := base64.StdEncoding.DecodeString(test.Content)
			if err != nil {
				t.Fatal(err)
			}
			name, description, err := Metadata(data)
			if (err == nil) != test.Valid || (test.Valid && (name != test.Name || description != test.Description)) {
				t.Fatalf("source valid=%v; got valid=%v name=%q description=%q error=%v", test.Valid, err == nil, name, description, err)
			}
		})
	}
}
func TestMetadataBoundsActualMarkdownAndDeepYAML(t *testing.T) {
	if _, _, err := Metadata([]byte("---\nname: Name\ndescription: Text\n---\n" + strings.Repeat("x", MarkdownLimit))); err == nil {
		t.Fatal("Markdown capacity ignored")
	}
	if _, _, err := Metadata([]byte("---\nname: Name\ndescription: Text\nextra: " + strings.Repeat("[", 200) + "0" + strings.Repeat("]", 200) + "\n---")); err == nil {
		t.Fatal("YAML depth bound ignored")
	}
}
