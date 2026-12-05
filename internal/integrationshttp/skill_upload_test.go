package integrationshttp

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func skillForm(t *testing.T, files int, fields [][2]string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for range files {
		file, err := form.CreateFormFile("file", "folder/skill.zip")
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(file, "synthetic zipped bytes")
	}
	for _, field := range fields {
		if err := form.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), form.FormDataContentType()
}
func TestSkillMultipartStagesFileFirstAndPreservesOriginalDefaults(t *testing.T) {
	for _, version := range []bool{false, true} {
		fields := [][2]string{{"tags", " 中文 "}, {"tags", "second"}}
		id := ""
		if version {
			id = "owned"
			fields = append(fields, [2]string{"expected_revision", "17"})
		}
		raw, media := skillForm(t, 1, fields)
		r := httptest.NewRequest("POST", "http://127.0.0.1/upload", bytes.NewReader(raw))
		r.Header.Set("Content-Type", media)
		staged, err := ReadSkillUpload(httptest.NewRecorder(), r, id)
		if err != nil {
			t.Fatal(err)
		}
		name := staged.File.Name()
		info, _ := staged.File.Stat()
		if info.Mode().Perm()&0077 != 0 {
			t.Fatal("public staging file")
		}
		data, _ := io.ReadAll(staged.File)
		if string(data) != "synthetic zipped bytes" || staged.Metadata.Enabled || staged.Metadata.ID != id {
			t.Fatal(staged.Metadata)
		}
		if version {
			if staged.Metadata.ExpectedRevision == nil || *staged.Metadata.ExpectedRevision != 17 || len(staged.Metadata.Tags) != 0 {
				t.Fatal(staged.Metadata)
			}
		} else if len(staged.Metadata.Tags) != 2 {
			t.Fatal(staged.Metadata)
		}
		if err = staged.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err = os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal("temporary archive retained")
		}
	}
}
func TestSkillMultipartRejectsAmbiguousOrUnboundedFields(t *testing.T) {
	for _, test := range []struct {
		files  int
		id     string
		fields [][2]string
	}{
		{0, "", nil}, {2, "", nil}, {1, "owned", nil},
		{1, "owned", [][2]string{{"expected_revision", "-1"}}},
		{1, "owned", [][2]string{{"expected_revision", "0"}, {"expected_revision", "1"}}},
		{1, "", [][2]string{{"enabled", "true"}, {"enabled", "false"}}},
		{1, "", [][2]string{{"tags", strings.Repeat("x", (64<<10)+1)}}},
	} {
		raw, media := skillForm(t, test.files, test.fields)
		r := httptest.NewRequest("POST", "http://127.0.0.1/upload", bytes.NewReader(raw))
		r.Header.Set("Content-Type", media)
		if staged, err := ReadSkillUpload(httptest.NewRecorder(), r, test.id); err == nil {
			staged.Close()
			t.Fatal("invalid multipart accepted", test.id)
		}
	}
}
