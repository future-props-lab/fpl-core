package dispatch

import (
	"context"
	"encoding/json"
	"testing"
)

func TestLifecycleCancellationRequiresExactUnissuedLocalProof(t *testing.T) {
	for _, mode := range []string{"empty", "dto", "wrong-owner", "wrong-app", "changed-request", "unknown-format", "unknown-field", "trailing", "future-envelope"} {
		t.Run(mode, func(t *testing.T) {
			s, e, _, fp := fixture(t)
			ctx := context.Background()
			r, _, err := s.Admit(ctx, "owner", "attempt", fp, e)
			if err != nil {
				t.Fatal(err)
			}
			done, err := s.CancelPrepared(ctx, r, nil)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "empty":
				done.Envelope.Value = nil
			case "dto":
				done.Envelope.Value = json.RawMessage(`{"status":"cancelled","execution_outcome":null}`)
			case "wrong-owner":
				done.Owner = "other-owner"
			case "wrong-app":
				done.Envelope.Request.ApplicationID = "other-app"
			case "changed-request":
				done.Envelope.Request.Prompt = "changed"
			case "unknown-format", "unknown-field":
				var v map[string]json.RawMessage
				json.Unmarshal(done.Envelope.Value, &v)
				if mode == "unknown-format" {
					v["format"] = json.RawMessage(`"future-v2"`)
				} else {
					v["future_evidence"] = json.RawMessage(`true`)
				}
				done.Envelope.Value, _ = json.Marshal(v)
			}
			raw, _ := json.Marshal(done.Envelope)
			if mode == "trailing" {
				raw = append(raw, []byte(` {}`)...)
			}
			if mode == "future-envelope" {
				var v map[string]json.RawMessage
				json.Unmarshal(raw, &v)
				v["unknown_evidence"] = json.RawMessage(`true`)
				raw, _ = json.Marshal(v)
			}
			if _, err = s.db.Exec(`UPDATE dispatch SET owner=?,result=? WHERE id=?`, done.Owner, string(raw), r.ID); err != nil {
				t.Fatal(err)
			}
			if blockers, err := s.LifecycleBlockers(ctx); err != nil || len(blockers) != 1 {
				t.Fatal("unknown/changed cancellation bypassed stop", mode, blockers, err)
			}
		})
	}
}
