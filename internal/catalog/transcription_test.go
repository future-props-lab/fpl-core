package catalog

import (
	"context"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestTranscriptionLanguageAliasesAndUnsupportedTranslation(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	_, err := c.Save(ctx, Document{Providers: []Provider{{ID: "p-asr", Name: "ASR", Kind: "openai", Enabled: true, Models: []Model{{ID: "asr", Slug: "whisper-1", Enabled: true, Capabilities: []string{"speech_recognition"}}}}}}, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ input, expected string }{{"ZH_CN", "zh"}, {"en-US", "en"}, {"fr", "auto"}, {"", "auto"}} {
		v, err := c.TranscriptionParameters(ctx, protocol.TranscriptionParameterRequest{ModelID: "asr", ByteSize: 100, Parameters: map[string]any{"language": test.input}})
		if err != nil || v.Parameters["language"] != test.expected || v.ByteLimit != protocol.MaxTranscriptionBytes {
			t.Fatal("language contract", test, err)
		}
	}
	if _, err := c.TranscriptionParameters(ctx, protocol.TranscriptionParameterRequest{ModelID: "asr", ByteSize: 100, Parameters: map[string]any{"target_language": "en"}}); err == nil {
		t.Fatal("unadvertised translation accepted")
	}
	if _, err := c.TranscriptionParameters(ctx, protocol.TranscriptionParameterRequest{ModelID: "asr", ByteSize: protocol.MaxTranscriptionBytes + 1}); err == nil {
		t.Fatal("oversized ASR original accepted")
	}
	if _, err := c.TranscriptionParameters(ctx, protocol.TranscriptionParameterRequest{ModelID: "missing", ByteSize: 100}); err == nil {
		t.Fatal("missing ASR model accepted")
	}
	result, err := c.TranscriptionParameters(ctx, protocol.TranscriptionParameterRequest{ModelID: "asr", ByteSize: 100, Mode: "galgame", Parameters: map[string]any{"language": "zh-CN"}})
	if err != nil || len(result.Parameters) != 1 || result.Parameters["language"] != "zh-CN" {
		t.Fatal("Galgame language receipt changed", err)
	}
}
