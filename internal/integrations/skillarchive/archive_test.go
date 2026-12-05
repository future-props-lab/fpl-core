package skillarchive

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

//go:embed source-archives.json
var sourceArchives []byte

func TestArchiveInspectionMatchesSourceStagingWithoutCreatingFacts(t *testing.T) {
	var cases []struct {
		Label, Archive            string
		Valid                     bool
		Name, Description, SHA256 string
		ExpandedBytes             int64 `json:"expanded_bytes"`
		Files                     []struct {
			Path   string
			Bytes  int64
			SHA256 string
		}
	}
	if err := json.Unmarshal(sourceArchives, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		t.Run(test.Label, func(t *testing.T) {
			raw, err := base64.StdEncoding.DecodeString(test.Archive)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := Inspect(context.Background(), bytes.NewReader(raw), int64(len(raw)))
			if (err == nil) != test.Valid {
				t.Fatalf("source valid=%v got %v", test.Valid, err)
			}
			if !test.Valid {
				return
			}
			if plan.Name != test.Name || plan.Description != test.Description || plan.SHA256 != test.SHA256 || plan.ExpandedBytes != test.ExpandedBytes || len(plan.Files) != len(test.Files) {
				t.Fatal("source metadata mismatch", plan)
			}
			for i, file := range plan.Files {
				want := test.Files[i]
				if file.Path != want.Path || file.Bytes != want.Bytes || file.SHA256 != want.SHA256 {
					t.Fatal("source member mismatch", file, want)
				}
				if err = file.Copy(context.Background(), io.Discard); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
func zipMembers(t *testing.T, names []string) []byte {
	var buffer bytes.Buffer
	z := zip.NewWriter(&buffer)
	for _, name := range names {
		file, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		body := "actual member bytes"
		if name == "SKILL.md" {
			body = "---\nname: Name\ndescription: Description\n---\n"
		}
		if _, err = io.WriteString(file, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
func TestArchiveInspectionRejectsCapacityCorruptionAndCancellation(t *testing.T) {
	raw := zipMembers(t, []string{"SKILL.md", "file.txt"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Inspect(ctx, bytes.NewReader(raw), int64(len(raw))); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := Inspect(context.Background(), bytes.NewReader(raw), ArchiveLimit+1); err == nil {
		t.Fatal("archive size cap ignored")
	}
	names := []string{"SKILL.md"}
	for i := 0; i < FileLimit; i++ {
		names = append(names, strings.Repeat("x", i/100+1)+"/"+string(rune(0x400+i))+".txt")
	}
	large := zipMembers(t, names)
	if _, err := Inspect(context.Background(), bytes.NewReader(large), int64(len(large))); err == nil {
		t.Fatal("file count cap ignored")
	}
	corrupt := bytes.Clone(raw)
	corrupt[40] ^= 0xff
	if _, err := Inspect(context.Background(), bytes.NewReader(corrupt), int64(len(corrupt))); err == nil {
		t.Fatal("corruption accepted")
	}
}

type rejectedArchiveOutput struct{ err error }

func (w rejectedArchiveOutput) Write([]byte) (int, error) { return 0, w.err }
func TestPlannedMemberRechecksChangedBytesAndPreservesOutputFailures(t *testing.T) {
	raw := zipMembers(t, []string{"SKILL.md"})
	plan, err := Inspect(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("synthetic disk write failed")
	if err = plan.Files[0].Copy(context.Background(), rejectedArchiveOutput{want}); !errors.Is(err, want) {
		t.Fatal("output failure mislabeled", err)
	}
	raw[40] ^= 0xff
	if err = plan.Files[0].Copy(context.Background(), io.Discard); err == nil {
		t.Fatal("changed staged bytes accepted")
	}
}
