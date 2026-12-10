package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestGoTranscriptionSendsOneOwnedMultipartAndPersistsText(t *testing.T) {
	ctx := context.Background()
	b, _ := brokerFixture(t, &testDriver{})
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	library, err := resources.Initialize(root, b.Store)
	if err != nil {
		t.Fatal(err)
	}
	resource, err := library.Put(ctx, bytes.NewReader([]byte("synthetic-audio")), "test.wav", "audio/wav", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := b.Catalog.Cipher.Encrypt("synthetic-asr-key")
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := json.Marshal(encoded)
	if _, err := b.Store.SaveConfig(ctx, "credential:test", secret, 0); err != nil {
		t.Fatal(err)
	}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer synthetic-asr-key" {
			t.Error("ASR request scope")
		}
		if err := r.ParseMultipartForm(11 << 20); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if r.FormValue("model") != "whisper-1" || r.FormValue("language") != "zh" || r.FormValue("response_format") != "json" {
			t.Error("ASR parameters")
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		if string(data) != "synthetic-audio" || header.Filename != "test.wav" {
			t.Error("wrong owned audio")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"text":"合成识别文本"}`)
	}))
	defer server.Close()
	driver := NewHTTPDriver(b.Catalog, library)
	var output strings.Builder
	result, err := driver.Execute(context.WithValue(ctx, modelAuthorityKey{}, ModelAuthority{id: "synthetic-authorized", check: func(context.Context) error { return nil }}), protocol.Execution{Kind: "model", Capability: "speech_recognition", Model: "whisper-1", ResourceIDs: []string{resource.ID}, Parameters: map[string]any{"language": "zh"}}, catalog.Connection{Kind: "openai", BaseURL: server.URL + "/v1", CredentialRef: "test"}, func(text string) error { output.WriteString(text); return nil })
	if err != nil || calls != 1 || output.String() != "合成识别文本" || !json.Valid(result) {
		t.Fatal("ASR receipt", err, calls, output.String())
	}
}
