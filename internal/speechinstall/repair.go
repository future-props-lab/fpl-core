package speechinstall

import (
	"bytes"
	"context"
	"io"
	"os"
	"path"
)

// The existing Installation must have been fully verified before Begin. Only
// this exact new repair intent may inspect it while its own maintenance gate is
// raised. Ordinary runtime Check continues to reject every pending gate.
func (i *Installation) checkForRepair(ctx context.Context, o *Operation, scope Scope) error {
	if i == nil || i.closed.Load() || o == nil || o.record.Request.Action != "repair" || i.store != o.store || i.model != o.record.Request.ModelID || i.weights == nil || i.environment == nil {
		return problem("install_repair_verified_existing_required")
	}
	if e := check(ctx, scope); e != nil {
		return e
	}
	if e := o.check(); e != nil {
		return e
	}
	_, raw, e := i.store.loadState()
	if e != nil || !bytes.Equal(raw, i.stateRaw) {
		return problem("install_repair_existing_changed")
	}
	if e = i.weights.check(ctx, scope); e != nil {
		return e
	}
	if i.environment != i.weights {
		return i.environment.check(ctx, scope)
	}
	return nil
}
func (o *Operation) copyExistingWeights(ctx context.Context, i *Installation, scope Scope) error {
	if e := i.checkForRepair(ctx, o, scope); e != nil {
		return e
	}
	if e := o.root.Mkdir("weights", 0700); e != nil {
		return problem("install_weights_exist")
	}
	for _, weight := range o.contract.Definition.Weights {
		if !privateRelative(weight.Path) {
			return problem("install_weight_path_invalid")
		}
		relative := path.Join("weights", weight.Path)
		input, e := openCodeFile(i.weights.operation.root, relative)
		if e != nil {
			return e
		}
		before, e := input.Stat()
		if e != nil || !sameVersion(before, i.weights.prepared.tree.versions[relative]) {
			input.Close()
			return problem("install_repair_weights_changed")
		}
		if e = o.root.MkdirAll(path.Dir(relative), 0700); e != nil {
			input.Close()
			return problem("install_weight_write_unconfirmed")
		}
		out, e := o.root.OpenFile(relative, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			input.Close()
			return problem("install_weight_write_unconfirmed")
		}
		digest, ce := copyHash(ctx, io.NewSectionReader(input, 0, weight.Size), out, weight.Size, scope)
		after, ae := input.Stat()
		ic := input.Close()
		se := out.Sync()
		oc := out.Close()
		if ce != nil || ae != nil || ic != nil || se != nil || oc != nil || !sameVersion(before, after) || digest != weight.SHA256 {
			return problem("install_repair_weights_changed")
		}
	}
	if e := i.checkForRepair(ctx, o, scope); e != nil {
		return e
	}
	return syncRoot(o.root)
}
