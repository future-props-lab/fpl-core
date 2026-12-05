package localspeech

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

const maxAudioBytes int64 = 256 << 20

type ReferenceFacts struct {
	ID       string `json:"id"`
	MIMEType string `json:"mime_type"`
	ByteSize int64  `json:"byte_size"`
	SHA256   string `json:"sha256"`
}
type OutputSummary struct {
	Name     string `json:"name"`
	MIMEType string `json:"mime_type"`
	ByteSize int64  `json:"byte_size"`
	SHA256   string `json:"sha256"`
}
type Observation struct {
	TaskID             string          `json:"task_id"`
	ApplicationID      string          `json:"application_id"`
	JobID              string          `json:"job_id"`
	PreparedSHA256     string          `json:"prepared_sha256,omitempty"`
	State              string          `json:"state"`
	Attempted          bool            `json:"attempted"`
	CleanupUnconfirmed bool            `json:"cleanup_unconfirmed,omitempty"`
	Output             *OutputSummary  `json:"output,omitempty"`
	Metrics            json.RawMessage `json:"metrics,omitempty"`
}

func (Observation) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private local speech observation>") }
func (Observation) MarshalJSON() ([]byte, error) { return nil, problem("private_speech_observation") }

type plainObservation Observation

func (o Observation) PrivateJSON() ([]byte, error) { return json.Marshal(plainObservation(o)) }

type jobRecord struct {
	Version        int              `json:"version"`
	Reference      ReferenceFacts   `json:"reference"`
	PreparedSHA256 string           `json:"prepared_sha256,omitempty"`
	Observation    plainObservation `json:"observation"`
}
type Job struct {
	mu           sync.Mutex
	closed, used bool
	path         string
	root         *os.Root
	directory    *privatefile.Directory
	info         os.FileInfo
	record       jobRecord
	raw          []byte
	output       *os.File
}

func (*Job) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private owned speech job>") }
func (*Job) MarshalJSON() ([]byte, error) { return nil, problem("private_speech_job") }
func validTask(id string) bool {
	v, e := uuid.Parse(id)
	return e == nil && v != uuid.Nil && v.String() == id
}
func validApp(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) > 0 && utf8.RuneCountInString(s) <= 100
}
func authorize(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Err() != nil || fn == nil || fn(ctx) != nil {
		return problem("speech_authorization_unavailable")
	}
	return nil
}

// CreateJob consumes only an already authorized reference FD. It creates one
// private, exclusive task directory in a caller-initialized private parent.
// Failure may return a partial Job; Close only releases handles, never removes
// any reference, output or marker. Existing task directories are never adopted.
func CreateJob(ctx context.Context, parent, taskID, applicationID string, reference *os.File, facts ReferenceFacts, auth func(context.Context) error) (*Job, error) {
	if !validTask(taskID) || !validApp(applicationID) || reference == nil || facts.ID == "" || facts.ByteSize <= 0 || facts.ByteSize > maxAudioBytes || !validSHA(facts.SHA256) {
		return nil, problem("invalid_speech_job")
	}
	if e := authorize(ctx, auth); e != nil {
		return nil, e
	}
	path, e := privatefile.CheckRoot(parent)
	if e != nil || !filepath.IsAbs(parent) || path != parent {
		return nil, problem("speech_job_root_invalid")
	}
	owner, e := os.OpenRoot(parent)
	if e != nil {
		return nil, problem("speech_job_root_unavailable")
	}
	defer owner.Close()
	if e = owner.Mkdir(taskID, 0700); e != nil {
		return nil, problem("speech_job_exists_or_unavailable")
	}
	root, e := owner.OpenRoot(taskID)
	if e != nil {
		return nil, problem("speech_job_root_unavailable")
	}
	dir, e := privatefile.OpenDirectory(parent, taskID, false)
	if e != nil {
		root.Close()
		return nil, problem("speech_job_root_unavailable")
	}
	info, e := root.Stat(".")
	if e != nil {
		dir.Close()
		root.Close()
		return nil, problem("speech_job_root_unavailable")
	}
	j := &Job{root: root, directory: dir, path: filepath.Join(parent, taskID), info: info, record: jobRecord{Version: 1, Reference: facts, Observation: plainObservation{TaskID: taskID, ApplicationID: applicationID, JobID: uuid.NewString(), State: "preparing"}}}
	if e = j.persist(ctx); e != nil {
		return j, e
	}
	out, e := root.OpenFile("reference.audio", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return j, problem("speech_reference_exists")
	}
	defer out.Close()
	before, e := reference.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() != facts.ByteSize {
		return j, problem("speech_reference_invalid")
	}
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var total int64
	for total < facts.ByteSize {
		if e = authorize(ctx, auth); e != nil {
			return j, e
		}
		n, readErr := reference.ReadAt(buf[:min(int64(len(buf)), facts.ByteSize-total)], total)
		if n > 0 {
			w, we := out.Write(buf[:n])
			h.Write(buf[:w])
			total += int64(w)
			if we != nil || w != n {
				return j, problem("speech_reference_write_failed")
			}
		}
		if readErr != nil || n == 0 {
			return j, problem("speech_reference_read_failed")
		}
		if e = authorize(ctx, auth); e != nil {
			return j, e
		}
	}
	after, e := reference.Stat()
	if e != nil || !version(before, after) || hex.EncodeToString(h.Sum(nil)) != facts.SHA256 {
		return j, problem("speech_reference_integrity")
	}
	if e = out.Sync(); e != nil {
		return j, problem("speech_reference_unconfirmed")
	}
	if e = out.Close(); e != nil {
		return j, problem("speech_reference_unconfirmed")
	}
	j.record.Observation.State = "prepared"
	if e = j.persist(ctx); e != nil {
		return j, e
	}
	if e = authorize(ctx, auth); e != nil {
		return j, e
	}
	return j, nil
}
func (j *Job) check() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return problem("speech_job_closed")
	}
	real, e := privatefile.CheckRoot(j.path)
	named, ne := os.Lstat(j.path)
	held, he := j.root.Stat(".")
	if e != nil || ne != nil || he != nil || real != j.path || !os.SameFile(named, j.info) || !os.SameFile(held, j.info) {
		return problem("speech_job_root_changed")
	}
	if j.raw != nil {
		f, err := j.directory.Open(".speech-job.json", 128<<10)
		if err != nil {
			return problem("speech_job_record_changed")
		}
		defer f.Close()
		other, err := j.root.Open(".speech-job.json")
		if err != nil {
			return problem("speech_job_record_changed")
		}
		defer other.Close()
		info, err := f.Stat()
		otherInfo, otherErr := other.Stat()
		raw, readErr := io.ReadAll(f)
		if err != nil || otherErr != nil || readErr != nil || !os.SameFile(info, otherInfo) || info.Mode().Perm() != 0600 || !bytes.Equal(raw, j.raw) {
			return problem("speech_job_record_changed")
		}
	}
	return nil
}
func (j *Job) Close() error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	j.closed = true
	e1 := j.directory.Close()
	e2 := j.root.Close()
	var e3 error
	if j.output != nil {
		e3 = j.output.Close()
	}
	if e1 != nil || e2 != nil || e3 != nil {
		return problem("speech_job_close_unconfirmed")
	}
	return nil
}
func (j *Job) persist(ctx context.Context) error {
	if e := j.check(); e != nil {
		return e
	}
	raw, e := json.Marshal(j.record)
	if e != nil {
		return problem("speech_job_record_invalid")
	}
	f, e := j.root.OpenFile(".speech-job.json", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e == nil {
		if j.raw != nil {
			f.Close()
			return problem("speech_job_record_missing")
		}
		if _, e = f.Write(raw); e == nil {
			e = f.Sync()
		}
		f.Close()
	} else if os.IsExist(e) {
		_, e = j.directory.Replace(ctx, ".speech-job.json", bytes.NewReader(raw), 128<<10, func(old *os.File) error {
			if old == nil || j.raw == nil {
				return problem("speech_job_record_missing")
			}
			prior, err := io.ReadAll(io.LimitReader(old, 128<<10))
			if err != nil || !bytes.Equal(prior, j.raw) {
				return problem("speech_job_record_changed")
			}
			return nil
		})
	}
	if e != nil {
		return problem("speech_job_record_unconfirmed")
	}
	d, e := j.root.Open(".")
	if e != nil {
		return problem("speech_job_record_unconfirmed")
	}
	e = d.Sync()
	d.Close()
	if e != nil {
		return problem("speech_job_record_unconfirmed")
	}
	j.raw = append(j.raw[:0], raw...)
	return nil
}

type Result struct {
	job         *Job
	observation Observation
}

func (Result) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private local speech result>") }
func (Result) MarshalJSON() ([]byte, error) { return nil, problem("private_speech_result") }
func (r Result) Observation() Observation {
	o := r.observation
	o.Metrics = append(json.RawMessage(nil), o.Metrics...)
	if o.Output != nil {
		copy := *o.Output
		o.Output = &copy
	}
	return o
}

// Original returns a fresh caller-owned FD only for a positively completed
// worker result. Root's driver must still pass it to BindLocalOriginal and the
// common publisher under its own fresh task authority. No worker path is used.
func (r Result) Original(ctx context.Context, auth func(context.Context) error) (rootAbs, relative string, fd *os.File, expected OutputSummary, err error) {
	if r.job == nil || r.observation.State != "completed" || r.observation.Output == nil || r.observation.CleanupUnconfirmed {
		return "", "", nil, expected, problem("speech_output_unconfirmed")
	}
	if e := authorize(ctx, auth); e != nil {
		return "", "", nil, expected, e
	}
	if e := r.job.check(); e != nil {
		return "", "", nil, expected, e
	}
	file, e := r.job.directory.Open("speech.wav", maxAudioBytes)
	if e != nil {
		return "", "", nil, expected, problem("speech_output_unavailable")
	}
	actual, e := hashOutput(ctx, file, auth)
	if e != nil || actual != *r.observation.Output {
		file.Close()
		return "", "", nil, expected, problem("speech_output_changed")
	}
	if e = authorize(ctx, auth); e != nil {
		file.Close()
		return "", "", nil, expected, e
	}
	return r.job.path, "speech.wav", file, actual, nil
}
func hashOutput(ctx context.Context, f *os.File, auth func(context.Context) error) (OutputSummary, error) {
	var result OutputSummary
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Mode().Perm() != 0600 || before.Size() <= 0 || before.Size() > maxAudioBytes {
		return result, problem("speech_output_invalid")
	}
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var count int64
	for {
		if e = authorize(ctx, auth); e != nil {
			return result, e
		}
		n, err := f.ReadAt(buf, count)
		if n > 0 {
			h.Write(buf[:n])
			count += int64(n)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return result, problem("speech_output_read_failed")
		}
		if count > maxAudioBytes {
			return result, problem("speech_output_invalid")
		}
	}
	after, e := f.Stat()
	if e != nil || !version(before, after) || count != before.Size() {
		return result, problem("speech_output_changed")
	}
	return OutputSummary{"speech.wav", "audio/wav", count, hex.EncodeToString(h.Sum(nil))}, nil
}
