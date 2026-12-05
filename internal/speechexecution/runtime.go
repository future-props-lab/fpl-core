package speechexecution

import (
	"context"
	"os"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// RuntimeProvider is configured by the account owner. Resolve may verify an
// installed environment and current activation, but never installs it. JobRoot
// is a separate, fixed local recovery location and must not load model weights.
type RuntimeProvider interface {
	Resolve(context.Context, string) (Runtime, error)
	JobRoot(context.Context, string) (string, error)
}
type Runtime interface {
	ModelID() string
	JobRoot() string
	Check(context.Context) error
	Run(context.Context, localspeech.Scope, localspeech.Prepared, *localspeech.Job) (RuntimeResult, error)
}
type RuntimeResult interface {
	Observation() localspeech.Observation
	Original(context.Context, func(context.Context) error) (string, string, *os.File, localspeech.OutputSummary, error)
	Close() error
}

// ConfiguredRuntime adapts the separately managed attestation and supervisor.
// A directory, enabled catalog entry or zero value cannot make it ready.
type ConfiguredRuntime struct {
	Model, Root string
	Attestation *localspeech.Attestation
	Supervisor  *localspeech.Supervisor
}

func (r *ConfiguredRuntime) ModelID() string {
	if r == nil {
		return ""
	}
	return r.Model
}
func (r *ConfiguredRuntime) JobRoot() string {
	if r == nil {
		return ""
	}
	return r.Root
}
func (r *ConfiguredRuntime) Check(ctx context.Context) error {
	if r == nil || r.Attestation == nil || r.Supervisor == nil || r.Model == "" || r.Attestation.ModelID() != r.Model {
		return unavailable()
	}
	if root, e := privatefile.CheckRoot(r.Root); e != nil || root != r.Root {
		return unavailable()
	}
	if e := r.Attestation.Check(ctx); e != nil {
		return unavailable()
	}
	return nil
}
func (r *ConfiguredRuntime) Run(ctx context.Context, scope localspeech.Scope, p localspeech.Prepared, j *localspeech.Job) (RuntimeResult, error) {
	if e := r.Check(ctx); e != nil {
		return nil, e
	}
	if p.Model() != r.Model {
		return nil, unavailable()
	}
	result, e := r.Supervisor.Run(ctx, scope, p, r.Attestation, j)
	return result, e
}
