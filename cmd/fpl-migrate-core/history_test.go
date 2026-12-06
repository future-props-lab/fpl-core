package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryCommandRequiresPrivateExplicitPreparingProfile(t *testing.T) {
	for _, args := range [][]string{{"preserve-history"}, {"preserve-history", "--request", "relative"}, {"preserve-history", "--unknown", "value"}} {
		var out bytes.Buffer
		if run(context.Background(), args, &out) == 0 {
			t.Fatal("invalid history command accepted")
		}
		var report historyReport
		if json.Unmarshal(out.Bytes(), &report) != nil || report.OK || report.Activated {
			t.Fatal("invalid history command declared activation")
		}
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(base, 0700)
	path := filepath.Join(base, "private.json")
	os.WriteFile(path, []byte(`{"core_root":"/must-not-exist","source_owner":"private-original-account","unknown":true}`), 0600)
	var out bytes.Buffer
	if run(context.Background(), []string{"preserve-history", "--request", path}, &out) == 0 || bytes.Contains(out.Bytes(), []byte("private-original-account")) {
		t.Fatal("private request accepted or leaked")
	}
	for _, data := range []string{`{"source_owner":"a","source_owner":"b"}`, `{"SourceOwner":"a","sourceowner":"b"}`, `{"source_owner":null}`, `{} {}`} {
		var q historyRequest
		if decodeObject([]byte(data), &q) == nil {
			t.Fatal("ambiguous private history request admitted")
		}
	}
}
