package localspeech

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

type Scope struct {
	TaskID, ApplicationID string
	Authorize             func(context.Context) error
	Observe               func(Observation) error
}
type Options struct{ IdleTimeout, RequestTimeout time.Duration }
type Supervisor struct {
	mu           sync.Mutex
	serial       chan struct{}
	ctx          context.Context
	cancel       context.CancelFunc
	closed, busy bool
	child        *process.DuplexSession
	reader       *bufio.Reader
	attestation  *Attestation
	idle         *time.Timer
	idleVersion  uint64
	options      Options
	cleanup      error
}

// NewSupervisor never launches anything. Timeouts may be shortened for explicit
// use cases, but cannot exceed Source's 300s idle / 600s request limits.
func NewSupervisor(o Options) (*Supervisor, error) {
	if o.IdleTimeout == 0 {
		o.IdleTimeout = 300 * time.Second
	}
	if o.RequestTimeout == 0 {
		o.RequestTimeout = 600 * time.Second
	}
	if o.IdleTimeout < 0 || o.IdleTimeout > 300*time.Second || o.RequestTimeout < 0 || o.RequestTimeout > 600*time.Second {
		return nil, problem("invalid_speech_timeout")
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Supervisor{serial: make(chan struct{}, 1), ctx: ctx, cancel: cancel, options: o}, nil
}
func (s *Supervisor) Close() error {
	s.mu.Lock()
	s.closed = true
	s.idleVersion++
	s.cancel()
	if s.idle != nil {
		s.idle.Stop()
	}
	child := s.child
	s.mu.Unlock()
	// Do not join the Run goroutine: Close may be called by its fresh authority
	// callback. Joining the owned process is sufficient and does not deadlock.
	if child != nil {
		if e := child.Close(); e != nil {
			s.mu.Lock()
			s.cleanup = problem("speech_process_cleanup_unconfirmed")
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanup
}
func (s *Supervisor) stopChild() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	child := s.child
	if child != nil {
		if e := child.Close(); e != nil {
			s.cleanup = problem("speech_process_cleanup_unconfirmed")
			return s.cleanup
		}
	}
	s.child = nil
	s.reader = nil
	s.attestation = nil
	return nil
}
func (s *Supervisor) finish() {
	s.mu.Lock()
	s.busy = false
	s.idleVersion++
	version := s.idleVersion
	if !s.closed && s.child != nil {
		s.idle = time.AfterFunc(s.options.IdleTimeout, func() {
			select {
			case s.serial <- struct{}{}:
				defer func() { <-s.serial }()
				s.mu.Lock()
				busy := s.busy || s.idleVersion != version
				s.mu.Unlock()
				if !busy {
					_ = s.stopChild()
				}
			default:
			}
		})
	}
	s.mu.Unlock()
}
func (s *Supervisor) session(ctx context.Context, a *Attestation) (*process.DuplexSession, *bufio.Reader, error) {
	s.mu.Lock()
	changed := s.child != nil && s.attestation != a
	s.mu.Unlock()
	if changed {
		if e := s.stopChild(); e != nil {
			return nil, nil, e
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.cleanup != nil || ctx.Err() != nil {
		return nil, nil, problem("speech_supervisor_unavailable")
	}
	if s.child == nil {
		// No inherited os.Environ, API keys, PYTHONPATH, user site or implicit host
		// interpreter. HOME is the explicit isolated environment, not the host home.
		env := []string{"PATH=" + filepath.Dir(a.executableLink) + ":/usr/bin:/bin", "LANG=en_US.UTF-8", "HOME=" + a.environment, "PYTHONNOUSERSITE=1", "PYTHONDONTWRITEBYTECODE=1", "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1"}
		child, e := process.StartDuplex(s.ctx, process.DuplexOptions{Executable: a.executableLink, Args: []string{"-I", "-B", a.worker, a.modelRoot()}, Dir: a.environment, Env: env, GracePeriod: 250 * time.Millisecond})
		if e != nil {
			return nil, nil, problem("speech_process_start_failed")
		}
		s.child = child
		s.reader = bufio.NewReaderSize(child.Stdout(), 65536)
		s.attestation = a
	}
	return s.child, s.reader, nil
}
func (a *Attestation) modelRoot() string { return a.roots[len(a.roots)-1].path }

type exchangeReply struct {
	raw []byte
	err error
}

func (s *Supervisor) exchange(ctx context.Context, scope Scope, a *Attestation, child *process.DuplexSession, reader *bufio.Reader, input []byte) ([]byte, error) {
	if e := authorize(ctx, scope.Authorize); e != nil {
		return nil, e
	}
	if e := a.Check(ctx); e != nil {
		return nil, e
	}
	done := make(chan exchangeReply, 1)
	go func() {
		_, e := child.Stdin().Write(input)
		if e != nil {
			done <- exchangeReply{err: problem("speech_write_unconfirmed")}
			return
		}
		line, e := reader.ReadSlice('\n')
		if e != nil || len(line) > 65536 {
			done <- exchangeReply{err: problem("speech_response_unconfirmed")}
			return
		}
		done <- exchangeReply{raw: append([]byte(nil), line...)}
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case reply := <-done:
			if reply.err != nil {
				return reply.raw, reply.err
			}
			// Keep a positive response even if fresh authorization was revoked late.
			return reply.raw, errors.Join(authorize(ctx, scope.Authorize), a.Check(ctx))
		case <-ticker.C:
			if e := authorize(ctx, scope.Authorize); e != nil {
				_ = child.Close()
				reply := <-done
				return reply.raw, e
			}
		case <-ctx.Done():
			_ = child.Close()
			reply := <-done
			return reply.raw, problem("speech_wait_cancelled")
		}
	}
}

func (s *Supervisor) Run(ctx context.Context, scope Scope, p Prepared, a *Attestation, j *Job) (Result, error) {
	if j == nil || a == nil || scope.Observe == nil || scope.TaskID != j.record.Observation.TaskID || scope.ApplicationID != j.record.Observation.ApplicationID || p.model != a.model || p.reference.ID != j.record.Reference.ID || p.reference.MIMEType != j.record.Reference.MIMEType {
		return Result{}, problem("invalid_speech_scope")
	}
	select {
	case s.serial <- struct{}{}:
		defer func() { <-s.serial }()
	case <-ctx.Done():
		return Result{}, problem("speech_wait_cancelled")
	case <-s.ctx.Done():
		return Result{}, problem("speech_supervisor_closed")
	}
	s.mu.Lock()
	if s.idle != nil {
		s.idle.Stop()
	}
	s.busy = true
	s.idleVersion++
	closed := s.closed
	s.mu.Unlock()
	defer s.finish()
	if closed {
		return Result{}, problem("speech_supervisor_closed")
	}
	runCtx, cancel := context.WithTimeout(ctx, s.options.RequestTimeout)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	if e := authorize(runCtx, scope.Authorize); e != nil {
		return Result{}, e
	}
	if e := a.Check(runCtx); e != nil {
		return Result{}, e
	}
	if e := j.check(); e != nil {
		return Result{}, e
	}
	j.mu.Lock()
	if j.used || j.closed || j.record.Observation.State != "prepared" {
		j.mu.Unlock()
		return Result{}, problem("speech_job_already_used")
	}
	j.used = true
	j.mu.Unlock()
	snapshot, e := p.Snapshot()
	if e != nil {
		return Result{}, e
	}
	if _, e = RestorePrepared(snapshot); e != nil {
		return Result{}, e
	}
	reference, e := j.directory.Open("reference.audio", maxAudioBytes)
	if e != nil {
		return Result{}, problem("speech_reference_unavailable")
	}
	referenceFacts, e := hashOutput(runCtx, reference, scope.Authorize)
	reference.Close()
	if e != nil || referenceFacts.ByteSize != j.record.Reference.ByteSize || referenceFacts.SHA256 != j.record.Reference.SHA256 {
		return Result{}, problem("speech_reference_changed")
	}
	output, e := j.root.OpenFile("speech.wav", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return Result{}, problem("speech_output_already_exists")
	}
	j.mu.Lock()
	if j.closed {
		j.mu.Unlock()
		output.Close()
		return Result{}, problem("speech_job_closed")
	}
	j.output = output
	j.mu.Unlock()
	j.record.PreparedSHA256 = sha(snapshot)
	j.record.Observation.PreparedSHA256 = j.record.PreparedSHA256
	j.record.Observation.State = "issued"
	j.record.Observation.Attempted = true
	if e = j.persist(runCtx); e != nil {
		return Result{}, e
	}
	if e = scope.Observe(Observation(j.record.Observation)); e != nil {
		return Result{j, Observation(j.record.Observation)}, problem("speech_observation_unconfirmed")
	}
	child, reader, startErr := s.session(runCtx, a)
	var raw []byte
	runErr := startErr
	if startErr == nil {
		payload, _ := object(p.payload)
		payload["reference_path"] = filepath.Join(j.path, "reference.audio")
		payload["output_path"] = filepath.Join(j.path, "speech.wav")
		wire, _ := json.Marshal(payload)
		if len(wire)+1 > 65536 {
			runErr = problem("speech_request_too_large")
		} else {
			raw, runErr = s.exchange(runCtx, scope, a, child, reader, append(wire, '\n'))
		}
	}
	state, metrics, responseErr := parseResponse(raw, p)
	if responseErr != nil {
		runErr = errors.Join(runErr, responseErr)
	}
	if runErr != nil || state != "completed" {
		stopErr := s.stopChild()
		runErr = errors.Join(runErr, stopErr)
		j.record.Observation.CleanupUnconfirmed = stopErr != nil
	}
	// Retaining an already-issued private original/receipt after cancellation is
	// not new execution or publication. Keep confirmed output even on late revoke.
	durable, finish := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer finish()
	j.record.Observation.State = state
	j.record.Observation.Metrics = metrics
	if output.Sync() != nil {
		runErr = errors.Join(runErr, problem("speech_output_unconfirmed"))
		j.record.Observation.State = "unconfirmed"
	}
	if out, hashErr := hashOutput(durable, output, func(context.Context) error { return nil }); hashErr == nil {
		named, nerr := j.directory.Open("speech.wav", maxAudioBytes)
		if nerr == nil {
			namedInfo, _ := named.Stat()
			heldInfo, _ := output.Stat()
			named.Close()
			if version(namedInfo, heldInfo) {
				j.record.Observation.Output = &out
			} else {
				runErr = errors.Join(runErr, problem("speech_output_changed"))
				j.record.Observation.State = "unconfirmed"
			}
		}
	} else if state == "completed" {
		runErr = errors.Join(runErr, hashErr)
		j.record.Observation.State = "unconfirmed"
	}
	if j.record.Observation.State == "completed" && j.record.Observation.Output == nil {
		j.record.Observation.State = "unconfirmed"
		runErr = errors.Join(runErr, problem("speech_output_missing"))
	}
	if e = j.persist(durable); e != nil {
		runErr = errors.Join(runErr, e)
	}
	result := Result{j, Observation(j.record.Observation)}
	if e = scope.Observe(result.Observation()); e != nil {
		runErr = errors.Join(runErr, problem("speech_observation_unconfirmed"))
	}
	runErr = errors.Join(runErr, authorize(runCtx, scope.Authorize))
	if runErr != nil {
		if stopErr := s.stopChild(); stopErr != nil {
			j.record.Observation.CleanupUnconfirmed = true
			runErr = errors.Join(runErr, stopErr, j.persist(durable))
			result = Result{j, Observation(j.record.Observation)}
			if scope.Observe(result.Observation()) != nil {
				runErr = errors.Join(runErr, problem("speech_observation_unconfirmed"))
			}
		}
	}
	return result, runErr
}

func parseResponse(raw []byte, p Prepared) (string, json.RawMessage, error) {
	if len(raw) == 0 || len(raw) > 65536 {
		return "unconfirmed", nil, problem("speech_response_unconfirmed")
	}
	var fields map[string]json.RawMessage
	d := json.NewDecoder(bytes.NewReader(raw))
	if d.Decode(&fields) != nil || d.Decode(new(any)) != io.EOF || fields == nil {
		return "unconfirmed", nil, problem("speech_response_invalid")
	}
	for k := range fields {
		if !member(k, "ok", "message", "sample_rate", "duration_seconds", "elapsed_seconds", "peak_memory_bytes", "process_peak_memory_bytes") && !(p.model == Zonos && member(k, "seed", "clone_mode", "emotion", "controls")) {
			return "unconfirmed", nil, problem("speech_response_invalid")
		}
	}
	if !bytes.Equal(fields["ok"], []byte("true")) && !bytes.Equal(fields["ok"], []byte("false")) {
		return "unconfirmed", nil, problem("speech_response_invalid")
	}
	var ok bool
	if json.Unmarshal(fields["ok"], &ok) != nil {
		return "unconfirmed", nil, problem("speech_response_invalid")
	}
	if !ok {
		return "failed", nil, problem("speech_worker_rejected")
	}
	for _, key := range []string{"sample_rate", "duration_seconds", "elapsed_seconds", "peak_memory_bytes", "process_peak_memory_bytes"} {
		var number json.Number
		if len(fields[key]) == 0 || fields[key][0] == '"' || json.Unmarshal(fields[key], &number) != nil {
			return "unconfirmed", nil, problem("speech_response_invalid")
		}
		f, e := strconv.ParseFloat(number.String(), 64)
		if e != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || (key == "sample_rate" && f == 0) {
			return "unconfirmed", nil, problem("speech_response_invalid")
		}
		if member(key, "sample_rate", "peak_memory_bytes", "process_peak_memory_bytes") {
			if _, e = strconv.ParseUint(number.String(), 10, 64); e != nil {
				return "unconfirmed", nil, problem("speech_response_invalid")
			}
		}
	}
	if p.model == Zonos {
		var seed uint32
		var mode, emotion string
		if json.Unmarshal(fields["seed"], &seed) != nil || json.Unmarshal(fields["clone_mode"], &mode) != nil || !member(mode, "embedding", "reference") || json.Unmarshal(fields["emotion"], &emotion) != nil || !member(emotion, "neutral", "happy", "angry", "sad", "serene", "scared", "confused") {
			return "unconfirmed", nil, problem("speech_response_invalid")
		}
		if len(fields["controls"]) == 0 {
			return "unconfirmed", nil, problem("speech_response_invalid")
		}
		payload, _ := object(p.payload)
		if mode != payload["clone_mode"] || emotion != payload["emotion"] {
			return "unconfirmed", nil, problem("speech_response_invalid")
		}
		if emotion == "neutral" {
			if !bytes.Equal(fields["controls"], []byte("null")) {
				return "unconfirmed", nil, problem("speech_response_invalid")
			}
		} else {
			var controls map[string]json.RawMessage
			if json.Unmarshal(fields["controls"], &controls) != nil || len(controls) != 1 {
				return "unconfirmed", nil, problem("speech_response_invalid")
			}
			value := controls["emotions."+emotion]
			var number json.Number
			if len(value) == 0 || value[0] == '"' || json.Unmarshal(value, &number) != nil {
				return "unconfirmed", nil, problem("speech_response_invalid")
			}
			actual, err := strconv.ParseFloat(number.String(), 64)
			strength, _ := strconv.ParseFloat(payload["emotion_strength"].(json.Number).String(), 64)
			multiplier := map[string]float64{"happy": 3, "angry": 3, "sad": 6, "serene": 4, "scared": 8, "confused": 2}[emotion]
			if err != nil || actual != strength*multiplier {
				return "unconfirmed", nil, problem("speech_response_invalid")
			}
		}
	}
	delete(fields, "ok")
	delete(fields, "message")
	metrics, _ := json.Marshal(fields)
	return "completed", metrics, nil
}
