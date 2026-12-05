package execution

import (
	"context"
	"fmt"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type modelAuthorityKey struct{}

// ModelAuthority is installed only by the broker after its durable issue CAS.
// Its live callback rechecks the original credential/application and task fence;
// serializing a request, journal or task ID cannot construct this capability.
type ModelAuthority struct {
	id       string
	check    func(context.Context) error
	recovery bool
}

func (a ModelAuthority) TaskID() string   { return a.id }
func (a ModelAuthority) IsRecovery() bool { return a.recovery }
func (a ModelAuthority) Check(ctx context.Context) error {
	if a.check == nil || a.id == "" {
		return fault.New(403, "model_authority_required", "缺少本次模型执行授权")
	}
	return a.check(ctx)
}
func (ModelAuthority) Format(s fmt.State, _ rune) { fmt.Fprint(s, "<private model authority>") }
func (ModelAuthority) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("model authority cannot be serialized")
}
func CurrentModelAuthority(ctx context.Context) (ModelAuthority, bool) {
	a, ok := ctx.Value(modelAuthorityKey{}).(ModelAuthority)
	return a, ok && a.check != nil && a.id != ""
}

func (b *Broker) modelContext(ctx context.Context, task taskstore.Task) context.Context {
	authority := ModelAuthority{id: task.ID, check: func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := b.authorizeCredential(ctx, task.CredentialID); err != nil {
			return err
		}
		if b.Authorize != nil {
			if err := b.Authorize(ctx, task.Request.ApplicationID); err != nil {
				return err
			}
		}
		current, err := b.Store.Task(ctx, task.ID)
		if err != nil {
			return err
		}
		if current.Outcome != nil || current.Status != "running" && current.Status != "processing" {
			return fault.New(409, "model_attempt_stopped", "原模型执行已停止；未继续外部请求")
		}
		return nil
	}}
	return context.WithValue(ctx, modelAuthorityKey{}, authority)
}
