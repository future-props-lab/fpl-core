package httpguard

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"testing"
)

func TestUploadPartPreservesUnsafeFilenameForOwnerValidation(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="upload"; filename="../unsafe.txt"`}, "Content-Type": {"application/octet-stream"}})
	if err != nil {
		t.Fatal(err)
	}
	part.Write([]byte{0, 1, 255})
	writer.Close()
	r := httptest.NewRequest("POST", "http://127.0.0.1/imports", &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	in, name, err := UploadPart(r, "upload")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	data, _ := io.ReadAll(in)
	if name != "../unsafe.txt" || !bytes.Equal(data, []byte{0, 1, 255}) {
		t.Fatal("upload normalized unsafe name or content", name, data)
	}
	if _, _, err = UploadPart(httptest.NewRequest("POST", "http://127.0.0.1/imports", bytes.NewBufferString("broken")), "upload"); err == nil {
		t.Fatal("non-multipart accepted")
	}
}
