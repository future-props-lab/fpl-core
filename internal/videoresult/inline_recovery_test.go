package videoresult

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"testing"
)

func TestInlineSelectedSummaryRecoversAfterRestartWithoutCapability(t *testing.T) {
	s, lib, _ := fixture(t)
	id := uuid.NewString()
	o, e := inlinePoll(t, s, id, inlineBody("data:text/plain;base64,QUJD"), observed)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := o.PrivateJSON()
	if e != nil {
		t.Fatal(e)
	}
	var selected struct {
		Inline videoprovider.InlineSummary `json:"inline_result"`
	}
	if json.Unmarshal(raw, &selected) != nil || selected.Inline.RetentionID == "" || selected.Inline.DecodedSHA256 != digest([]byte("ABC")) {
		t.Fatal("missing durable binding")
	}
	if _, found, e := s.RecoverIfPresent(context.Background(), id, appID, allow, observed); found || e != nil {
		t.Fatal("candidate was main receipt")
	}
	s.Close()
	reopened, e := Open(s.path, lib)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	got, e := reopened.RecoverSelectedInline(context.Background(), id, appID, selected.Inline, allow, observed)
	if e != nil || got.SHA256 != digest([]byte("ABC")) {
		t.Fatal("selected original not recoverable", e)
	}
	again, found, e := reopened.RecoverIfPresent(context.Background(), id, appID, allow, observed)
	if e != nil || !found || again != got {
		t.Fatal("published receipt not recovered", e)
	}
}

func TestInlineSelectedRecoveryRejectsChangedSummaryAndOriginal(t *testing.T) {
	for _, change := range []string{"summary", "original", "receipt-and-original", "app", "root", "partial", "unknown-field"} {
		t.Run(change, func(t *testing.T) {
			s, _, _ := fixture(t)
			id := uuid.NewString()
			o, e := inlinePoll(t, s, id, inlineBody("data:text/plain;base64,QUJD"), observed)
			if e != nil {
				t.Fatal(e)
			}
			var summary videoprovider.InlineSummary
			result, _ := o.InlineResult()
			result.Use(func(r videoprovider.InlineRetention) error { summary = r.Summary(); return nil })
			leaf := id + ".inline-" + summary.RetentionID
			path := filepath.Join(s.path, leaf+".json")
			raw, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			var r inlineRecord
			if json.Unmarshal(raw, &r) != nil {
				t.Fatal("receipt")
			}
			app := appID
			switch change {
			case "summary":
				summary.DecodedSHA256 = digest([]byte("DEF"))
			case "original":
				os.WriteFile(filepath.Join(s.path, leaf+".media"), []byte("DEF"), 0600)
			case "receipt-and-original":
				os.WriteFile(filepath.Join(s.path, leaf+".media"), []byte("DEF"), 0600)
				r.Record.Download.ReadSHA256 = digest([]byte("DEF"))
				r.Record.Download.WrittenSHA256 = digest([]byte("DEF"))
				r.SummaryValue.DecodedSHA256 = digest([]byte("DEF"))
			case "app":
				app = "other-application"
			case "root":
				r.Record.RootID = uuid.NewString()
			case "partial":
				r.Record.Phase = "partial"
			}
			raw, _ = json.Marshal(r)
			if change == "unknown-field" {
				raw = append(raw[:len(raw)-1], []byte(`,"unknown":true}`)...)
			}
			os.WriteFile(path, raw, 0600)
			if _, e = s.RecoverSelectedInline(context.Background(), id, app, summary, allow, observed); e == nil {
				t.Fatal("unconfirmed candidate adopted")
			}
			if _, e = os.Stat(filepath.Join(s.path, id+".json")); !os.IsNotExist(e) {
				t.Fatal("failed candidate wrote main record")
			}
		})
	}
}

func TestRecoverIfPresentNeverTreatsDamagedOrPartialAsAbsent(t *testing.T) {
	for _, body := range []string{"bad-json", `{}`, `{"version":1,"version":1}`} {
		s, _, _ := fixture(t)
		id := uuid.NewString()
		os.WriteFile(filepath.Join(s.path, id+".json"), []byte(body), 0600)
		if _, found, e := s.RecoverIfPresent(context.Background(), id, appID, allow, observed); !found || e == nil {
			t.Fatal("damaged receipt treated as missing")
		}
	}
	s, _, _ := fixture(t)
	id := uuid.NewString()
	r := record{Version: 1, RootID: s.marker.ID, TaskID: id, ApplicationID: appID, ResourceID: ResourceID(id), Token: id + ".media", URLSHA256: digest([]byte("synthetic-url")), Phase: "partial"}
	if _, e := s.save(context.Background(), r, nil); e != nil {
		t.Fatal(e)
	}
	if _, found, e := s.RecoverIfPresent(context.Background(), id, appID, allow, observed); !found || e == nil {
		t.Fatal("partial treated as missing")
	}
}
