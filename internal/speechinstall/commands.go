package speechinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

type DependencyPolicy string

const (
	ApprovedOfflineCache DependencyPolicy = "approved_offline_cache"
	SourcePinnedPyPI     DependencyPolicy = "source_pinned_pypi"
)

// Policy selects permitted dependency transport only. It is not an approval;
// the original owning maintenance authority must still check every I/O stage.
func (p DependencyPolicy) valid() bool { return p == ApprovedOfflineCache || p == SourcePinnedPyPI }

type commandSpec struct {
	Step, Executable string
	Args, Env        []string
	Timeout          time.Duration
	Check            func(context.Context) error
}
type commandProof struct {
	Version            int    `json:"version"`
	OperationID        string `json:"operation_id"`
	Step               string `json:"step"`
	ExecutableSHA256   string `json:"executable_sha256"`
	ArgumentsSHA256    string `json:"arguments_sha256"`
	EnvironmentSHA256  string `json:"environment_sha256"`
	Phase              string `json:"phase"`
	Attempted          bool   `json:"attempted"`
	ExitCode           *int   `json:"exit_code,omitempty"`
	OutputSHA256       string `json:"output_sha256,omitempty"`
	OutputBytes        int64  `json:"output_bytes"`
	CleanupUnconfirmed bool   `json:"cleanup_unconfirmed"`
}

const commandOutputLimit = 64 << 10

func (o *Operation) command(ctx context.Context, spec commandSpec, scope Scope) (commandProof, error) {
	var proof commandProof
	if e := o.enter(ctx); e != nil {
		return proof, e
	}
	defer func() { <-o.serial }()
	if !oneOf(spec.Step, "venv", "dependencies", "official_packages", "dependency_check", "model_check") || !filepath.IsAbs(spec.Executable) || spec.Check == nil || spec.Timeout <= 0 || spec.Timeout > 30*time.Minute {
		return proof, problem("install_command_invalid")
	}
	if e := check(ctx, scope); e != nil {
		return proof, e
	}
	if e := o.check(); e != nil {
		return proof, e
	}
	if e := spec.Check(ctx); e != nil {
		return proof, e
	}
	executable, e := os.Open(spec.Executable)
	if e != nil {
		return proof, problem("install_executable_unavailable")
	}
	defer executable.Close()
	before, e := executable.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0111 == 0 || before.Size() > maxArchiveBytes {
		return proof, problem("install_executable_invalid")
	}
	digest, e := copyHash(ctx, io.NewSectionReader(executable, 0, before.Size()), io.Discard, before.Size(), scope)
	if e != nil {
		return proof, e
	}
	args, _ := json.Marshal(spec.Args)
	env, _ := json.Marshal(spec.Env)
	proof = commandProof{Version: 1, OperationID: o.record.OperationID, Step: spec.Step, ExecutableSHA256: digest, ArgumentsSHA256: sha(args), EnvironmentSHA256: sha(env), Phase: "issued"}
	raw, _ := json.Marshal(proof)
	name := "command-" + spec.Step + ".json"
	if e = exclusive(o.root, name, raw); e != nil {
		return proof, problem("install_command_exists_or_unconfirmed")
	}
	if e = scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "command_issued:" + spec.Step}); e != nil {
		return proof, problem("install_observation_unconfirmed")
	}
	if e = check(ctx, scope); e != nil {
		return proof, e
	}
	if e = spec.Check(ctx); e != nil {
		return proof, e
	}
	if e = o.check(); e != nil {
		return proof, e
	}
	run, cancel := context.WithTimeout(ctx, spec.Timeout)
	defer cancel()
	stop := context.AfterFunc(o.life, cancel)
	defer stop()
	child, e := process.StartDuplex(run, process.DuplexOptions{Executable: spec.Executable, Args: spec.Args, Dir: filepath.Join(o.store.path, "operation-"+o.record.OperationID), Env: spec.Env})
	if e != nil {
		return proof, problem("install_command_start_unconfirmed")
	}
	o.childMu.Lock()
	o.child = child
	o.childMu.Unlock()
	defer func() {
		child.Close()
		o.childMu.Lock()
		if o.child == child {
			o.child = nil
		}
		o.childMu.Unlock()
	}()
	proof.Attempted = true
	child.Stdin().Close()
	type response struct {
		bytes   []byte
		result  process.Result
		readErr error
		waitErr error
	}
	done := make(chan response, 1)
	go func() {
		raw, e := io.ReadAll(io.LimitReader(child.Stdout(), commandOutputLimit+1))
		if len(raw) > commandOutputLimit {
			_ = child.Close()
			e = problem("install_command_output_limit")
		}
		result, we := child.Wait()
		done <- response{raw, result, e, we}
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var received response
	var late error
waiting:
	for {
		select {
		case received = <-done:
			break waiting
		case <-ticker.C:
			if e = check(run, scope); e == nil {
				e = o.check()
			}
			if e == nil {
				e = spec.Check(run)
			}
			if e != nil {
				late = e
				_ = child.Close()
				received = <-done
				break waiting
			}
		case <-run.Done():
			late = run.Err()
			_ = child.Close()
			received = <-done
			break waiting
		}
	}
	closeErr := child.Close()
	proof.CleanupUnconfirmed = errors.Is(closeErr, process.ErrDuplexCleanup) || errors.Is(received.waitErr, process.ErrDuplexCleanup)
	proof.OutputBytes = int64(len(received.bytes))
	proof.OutputSHA256 = sha(received.bytes)
	proof.ExitCode = &received.result.ExitCode
	proof.Phase = "unconfirmed"
	current, ce := executable.Stat()
	named, ne := os.Stat(spec.Executable)
	intact := ce == nil && ne == nil && sameVersion(before, current) && sameVersion(before, named)
	if received.readErr == nil && closeErr == nil && !proof.CleanupUnconfirmed && received.result.ExitCode == 0 && intact && len(received.bytes) <= commandOutputLimit {
		proof.Phase = "confirmed"
	}
	if received.result.ExitCode > 0 && !proof.CleanupUnconfirmed && intact && received.readErr == nil {
		proof.Phase = "failed"
	}
	// A positive, actually waited child exit is retained even with late revocation.
	final, _ := json.Marshal(proof)
	durable, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelSave()
	_, persistErr := o.dir.Replace(durable, name, bytes.NewReader(final), recordLimit, func(prior *os.File) error {
		if prior == nil {
			return problem("install_command_receipt_missing")
		}
		actual, e := io.ReadAll(io.LimitReader(prior, recordLimit+1))
		if e != nil || !bytes.Equal(actual, raw) {
			return problem("install_command_receipt_changed")
		}
		return o.check()
	})
	observeErr := scope.Observe(Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "command_" + proof.Phase + ":" + spec.Step})
	if persistErr != nil || observeErr != nil {
		return proof, problem("install_command_receipt_unconfirmed")
	}
	if proof.Phase == "failed" {
		return proof, problem("install_command_failed")
	}
	if proof.Phase != "confirmed" || late != nil || run.Err() != nil || received.waitErr != nil {
		return proof, problem("install_command_unconfirmed")
	}
	if e = check(ctx, scope); e != nil {
		return proof, e
	}
	if e = spec.Check(ctx); e != nil {
		return proof, e
	}
	return proof, nil
}
func oneOf(value string, items ...string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func (o *Operation) stopChild() error {
	if o.cancelLife != nil {
		o.cancelLife()
	}
	o.childMu.Lock()
	child := o.child
	o.childMu.Unlock()
	if child != nil {
		return child.Close()
	}
	return nil
}
