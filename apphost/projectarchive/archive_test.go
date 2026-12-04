package projectarchive

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func nativeExport(t *testing.T) ([]byte, Manifest) {
	t.Helper()
	root := t.TempDir()
	source := filepath.Join(root, "original")
	data := []byte("Generated original 中文")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := os.CreateTemp(root, "snapshot-")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	sources := []Source{{ID: "generated", Bytes: int64(len(data)), Open: func(context.Context) (*os.File, error) { return os.Open(source) }}}
	manifest, err := Export(context.Background(), out, "galgame-workshop", json.RawMessage(`{"id":"generated-project"}`), json.RawMessage(`{"large":9007199254740993,"text":"合成"}`), sources, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	return raw, manifest
}
func TestPortableExportRoundTripKeepsExactOriginalAndJSONInteger(t *testing.T) {
	raw, manifest := nativeExport(t)
	ctx := context.Background()
	archive, err := Open(ctx, bytes.NewReader(raw), int64(len(raw)), "galgame-workshop", DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(archive.Project, []byte("9007199254740993")) || archive.Manifest.ProjectSHA != manifest.ProjectSHA {
		t.Fatal("project bytes or integer changed")
	}
	// Public descriptions can be inspected or copied without changing the proof
	// used for reading the original.
	archive.Manifest.Assets[0].SHA = strings.Repeat("0", 64)
	var original bytes.Buffer
	if err := archive.Copy(ctx, "generated", &original); err != nil || original.String() != "Generated original 中文" {
		t.Fatal("original did not round trip", err)
	}
	if err := archive.Copy(ctx, "foreign", io.Discard); err == nil {
		t.Fatal("undeclared original exposed")
	}
	if _, err := Open(ctx, bytes.NewReader(raw), int64(len(raw)), "video-editor", DefaultLimits()); err == nil {
		t.Fatal("cross-application archive accepted")
	}
	if DownloadName(" ../bad:name . ", "galgame-workshop") != "_bad_name-galgame-workshop-snapshot.zip" {
		t.Fatal("download name unsafe")
	}
}

func rewritten(t *testing.T, raw []byte, mutate func(map[string][]byte)) []byte {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string][]byte{}
	for _, f := range archive.File {
		reader, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[f.Name] = body
	}
	mutate(entries)
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for name, body := range entries {
		out, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}
func TestPortableInventoryRejectsAmbiguityBeforePublishingAnyBusinessState(t *testing.T) {
	raw, _ := nativeExport(t)
	for _, sample := range []struct {
		name   string
		mutate func(map[string][]byte)
	}{
		{"undeclared", func(m map[string][]byte) { m["extra"] = []byte("unexpected") }},
		{"traversal", func(m map[string][]byte) { m["../escape"] = []byte("unexpected") }},
		{"duplicate-casefold", func(m map[string][]byte) { m["MANIFEST.JSON"] = m["manifest.json"] }},
		{"missing", func(m map[string][]byte) { delete(m, "assets/000001") }},
		{"project-integrity", func(m map[string][]byte) { m["project.json"] = []byte(`{"changed":true}`) }},
		{"invalid-utf8", func(m map[string][]byte) { m["manifest.json"] = []byte{'{', '"', 'x', '"', ':', '"', 0xff, '"', '}'} }},
	} {
		t.Run(sample.name, func(t *testing.T) {
			data := rewritten(t, raw, sample.mutate)
			if _, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)), "galgame-workshop", DefaultLimits()); err == nil {
				t.Fatal("malformed inventory accepted")
			}
		})
	}
	changed := rewritten(t, raw, func(entries map[string][]byte) { entries["assets/000001"][0] = 'X' })
	archive, err := Open(context.Background(), bytes.NewReader(changed), int64(len(changed)), "galgame-workshop", DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.Copy(context.Background(), "generated", io.Discard); err == nil {
		t.Fatal("wrong original SHA accepted")
	}
	if _, err := Open(context.Background(), bytes.NewReader(raw), int64(len(raw)), "galgame-workshop", Limits{Bytes: 32, Files: 100}); err == nil {
		t.Fatal("archive capacity ignored")
	}
	if _, err := Open(context.Background(), bytes.NewReader(raw), int64(len(raw)), "galgame-workshop", Limits{Bytes: 8 << 30, Files: 2}); err == nil {
		t.Fatal("member count ignored")
	}
}
func TestPortableExportCancellationAndCapacityDoNotPublishAValidPackage(t *testing.T) {
	out, err := os.CreateTemp(t.TempDir(), "output-")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Export(ctx, out, "galgame-workshop", json.RawMessage(`{}`), json.RawMessage(`{}`), nil, DefaultLimits()); err == nil {
		t.Fatal("canceled export completed")
	}
	if _, err := Export(context.Background(), out, "galgame-workshop", json.RawMessage(`{}`), json.RawMessage(`{"payload":"generated"}`), nil, Limits{Bytes: 4, Files: 10}); err == nil {
		t.Fatal("structure-only package ignored capacity")
	}
}

func TestReadsProviderPythonPortableArchive(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-snapshot.zip")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := Open(context.Background(), bytes.NewReader(raw), int64(len(raw)), "galgame-workshop", DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(archive.Project, []byte("9007199254740993")) {
		t.Fatal("source project integer changed")
	}
	var original bytes.Buffer
	if err := archive.Copy(context.Background(), "generated", &original); err != nil || original.String() != "Generated Python original 中文" {
		t.Fatal("source package original changed", err)
	}
}
