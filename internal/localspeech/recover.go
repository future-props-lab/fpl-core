package localspeech

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// OpenCompletedJob is local-only recovery of a previously observed result.
// expected must come from the latest trusted private evidence for this exact
// task, never from HTTP input or an older completed event superseded by a later
// partial/cleanup-unconfirmed state. No directory/file is created, no engine can
// be run with this used handle, and nothing is removed. Caller must Close Result.
func OpenCompletedJob(ctx context.Context, parent, taskID, applicationID string, expected Observation, auth func(context.Context) error) (Result, error) {
	if !validTask(taskID) || !validApp(applicationID) || expected.TaskID != taskID || expected.ApplicationID != applicationID || !validTask(expected.JobID) || !validSHA(expected.PreparedSHA256) || expected.State != "completed" || !expected.Attempted || expected.CleanupUnconfirmed || expected.Output == nil {
		return Result{}, problem("speech_recovery_evidence_required")
	}
	if e := authorize(ctx, auth); e != nil {
		return Result{}, e
	}
	path, e := privatefile.CheckRoot(parent)
	if e != nil || !filepath.IsAbs(parent) || path != parent {
		return Result{}, problem("speech_job_root_invalid")
	}
	child := filepath.Join(parent, taskID)
	if checked, e := privatefile.CheckRoot(child); e != nil || checked != child {
		return Result{}, problem("speech_job_root_unavailable")
	}
	held, e := os.OpenRoot(child)
	if e != nil {
		return Result{}, problem("speech_job_root_unavailable")
	}
	dir, e := privatefile.OpenDirectory(parent, taskID, false)
	if e != nil {
		held.Close()
		return Result{}, problem("speech_job_root_unavailable")
	}
	info, e := held.Stat(".")
	if e != nil {
		dir.Close()
		held.Close()
		return Result{}, problem("speech_job_root_unavailable")
	}
	j := &Job{used: true, path: child, root: held, directory: dir, info: info}
	accepted := false
	defer func() {
		if !accepted {
			j.Close()
		}
	}()
	f, e := dir.Open(".speech-job.json", 128<<10)
	if e != nil {
		return Result{}, problem("speech_job_record_unavailable")
	}
	raw, e := io.ReadAll(f)
	f.Close()
	if e != nil {
		return Result{}, problem("speech_job_record_unavailable")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&j.record) != nil || d.Decode(new(any)) != io.EOF || j.record.Version != 1 || j.record.PreparedSHA256 != expected.PreparedSHA256 {
		return Result{}, problem("speech_job_record_invalid")
	}
	expectedRaw, e := expected.PrivateJSON()
	actualRaw, ae := Observation(j.record.Observation).PrivateJSON()
	if e != nil || ae != nil || !bytes.Equal(expectedRaw, actualRaw) {
		return Result{}, problem("speech_recovery_evidence_changed")
	}
	j.raw = append([]byte(nil), raw...)
	if e = j.check(); e != nil {
		return Result{}, e
	}
	result := Result{j, Observation(j.record.Observation)}
	_, _, original, _, e := result.Original(ctx, auth)
	if e != nil {
		return Result{}, e
	}
	if e = original.Close(); e != nil {
		return Result{}, problem("speech_original_close_unconfirmed")
	}
	if e = authorize(ctx, auth); e != nil {
		return Result{}, e
	}
	accepted = true
	return result, nil
}

// Close releases this result's owned job handles, without removing any file.
// Existing separately returned caller-owned Original FDs remain the caller's.
func (r Result) Close() error { return r.job.Close() }
