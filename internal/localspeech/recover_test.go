package localspeech

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCompletedJobRecoveryDoesNotStartWorkerAndCannotRun(t *testing.T) {
	a := syntheticRuntime(t, QwenSmall, protocolWorker)
	s := supervisor(t, Options{RequestTimeout: time.Second})
	parent := privateRoot(t)
	p, j := preparedJob(t, parent, QwenSmall, "hello")
	sc := scope(j)
	original, e := s.Run(context.Background(), sc, p, a, j)
	if e != nil {
		t.Fatal(e)
	}
	expected := original.Observation()
	s.Close()
	original.Close()
	before := countLines(filepath.Join(a.environment, "requests"))
	r, e := OpenCompletedJob(context.Background(), parent, sc.TaskID, sc.ApplicationID, expected, sc.Authorize)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	_, _, f, summary, e := r.Original(context.Background(), sc.Authorize)
	if e != nil || summary.SHA256 != expected.Output.SHA256 {
		t.Fatal("local original missing", e)
	}
	f.Close()
	other := supervisor(t, Options{RequestTimeout: time.Second})
	if _, e = other.Run(context.Background(), sc, p, a, r.job); e == nil {
		t.Fatal("recovered job granted execution")
	}
	if countLines(filepath.Join(a.environment, "requests")) != before {
		t.Fatal("recovery replayed inference")
	}
}
func TestRecoveryRejectsSupersededEvidenceChangedBytesAndUnknownRoots(t *testing.T) {
	for _, mode := range []string{"cleanup", "partial", "different-job", "changed-bytes", "missing", "denied"} {
		t.Run(mode, func(t *testing.T) {
			a := syntheticRuntime(t, QwenSmall, protocolWorker)
			s := supervisor(t, Options{RequestTimeout: time.Second})
			parent := privateRoot(t)
			p, j := preparedJob(t, parent, QwenSmall, "hello")
			sc := scope(j)
			r, e := s.Run(context.Background(), sc, p, a, j)
			if e != nil {
				t.Fatal(e)
			}
			expected := r.Observation()
			s.Close()
			switch mode {
			case "cleanup":
				j.record.Observation.CleanupUnconfirmed = true
				if e = j.persist(context.Background()); e != nil {
					t.Fatal(e)
				}
			case "partial":
				j.record.Observation.State = "unconfirmed"
				if e = j.persist(context.Background()); e != nil {
					t.Fatal(e)
				}
			case "different-job":
				expected.JobID = "00000000-0000-4000-8000-000000000001"
			case "changed-bytes":
				f, e := os.OpenFile(filepath.Join(j.path, "speech.wav"), os.O_WRONLY, 0)
				if e != nil {
					t.Fatal(e)
				}
				f.WriteAt([]byte{1}, 100)
				f.Close()
			case "missing":
				parent = filepath.Join(parent, "missing")
			case "denied":
				sc.Authorize = func(context.Context) error { return problem("denied") }
			}
			j.Close()
			got, e := OpenCompletedJob(context.Background(), parent, sc.TaskID, sc.ApplicationID, expected, sc.Authorize)
			if e == nil {
				got.Close()
				t.Fatal("invalid recovery succeeded")
			}
			if mode == "missing" {
				if _, e = os.Stat(parent); !os.IsNotExist(e) {
					t.Fatal("missing directory created")
				}
			}
			raw, _ := json.Marshal(expected.Output)
			if len(raw) == 0 {
				t.Fatal("expected output lost")
			}
		})
	}
}
