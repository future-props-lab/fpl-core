package filebrowserhttp

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestMultipartImportAcceptsMoreThanDefaultThousandPartsAndCleansPrivateStaging(t *testing.T) {
	var data bytes.Buffer
	m := multipart.NewWriter(&data)
	for i := 0; i < 1001; i++ {
		m.WriteField("paths", fmt.Sprintf("目录/%04d.txt", i))
		w, _ := m.CreateFormFile("files", "ignored.txt")
		w.Write([]byte("small"))
	}
	m.WriteField("request_id", "00112233-4455-4677-8899-aabbccddeeff")
	m.Close()
	r := httptest.NewRequest("POST", "http://127.0.0.1/import", bytes.NewReader(data.Bytes()))
	r.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	staged, err := DecodeImport(w, r, "directory")
	if err != nil {
		t.Fatal(err)
	}
	if len(staged.Batch.Members) != 1001 {
		t.Fatal(len(staged.Batch.Members))
	}
	dir := staged.directory
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal(info, err)
	}
	staged.Close()
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("staging retained", err)
	}
}
func TestMultipartImportRejectsDuplicateIdentityAndUnknownFields(t *testing.T) {
	for _, extra := range []string{"request_id", "account_id", "application_id", "paths"} {
		t.Run(extra, func(t *testing.T) {
			var data bytes.Buffer
			m := multipart.NewWriter(&data)
			m.WriteField("request_id", "00112233-4455-4677-8899-aabbccddeeff")
			m.WriteField("paths", "a.txt")
			w, _ := m.CreateFormFile("files", "a.txt")
			w.Write([]byte("text"))
			m.WriteField(extra, "unexpected")
			m.Close()
			r := httptest.NewRequest("POST", "http://127.0.0.1/import", strings.NewReader(data.String()))
			r.Header.Set("Content-Type", m.FormDataContentType())
			if staged, err := DecodeImport(httptest.NewRecorder(), r, "directory"); err == nil {
				staged.Close()
				t.Fatal("ambiguous/unknown field accepted")
			}
		})
	}
}
