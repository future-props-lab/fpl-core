package taskstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func readSourceConfigIntentFile(ctx context.Context, f *os.File) (sourceConfigIntent, error) {
	var out sourceConfigIntent
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm() != 0600 || before.Size() < 1 || before.Size() > sourceCatalogMaxBytes {
		return out, sourceConfigsInvalid()
	}
	raw, err := io.ReadAll(io.NewSectionReader(f, 0, before.Size()+1))
	if err != nil || int64(len(raw)) != before.Size() {
		return out, sourceConfigsInvalid()
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF {
		return out, sourceConfigsInvalid()
	}
	want, err := validateSourceConfigs(intentSourceConfigs(out))
	if err != nil {
		return out, err
	}
	a, _ := jsonio.Bytes(out)
	b, _ := jsonio.Bytes(want)
	if !bytes.Equal(a, b) || !bytes.Equal(raw, b) {
		return out, sourceConfigsInvalid()
	}
	after, err := f.Stat()
	if err != nil || !sourceConfigsSameVersion(before, after) {
		return out, sourceConfigsInvalid()
	}
	return want, nil
}
func (s *Store) readSourceConfigIntent(ctx context.Context) (sourceConfigIntent, bool, error) {
	d, err := privatefile.OpenDirectory(s.root, sourceCatalogIntentDirectory, false)
	if os.IsNotExist(err) {
		return sourceConfigIntent{}, false, nil
	}
	if err != nil {
		return sourceConfigIntent{}, false, sourceConfigsInvalid()
	}
	defer d.Close()
	frozen, err := d.Child("frozen", false)
	if err != nil {
		return sourceConfigIntent{}, false, sourceConfigsInvalid()
	}
	defer frozen.Close()
	f, err := frozen.Open("intent.json", sourceCatalogMaxBytes)
	if err != nil {
		return sourceConfigIntent{}, false, sourceConfigsInvalid()
	}
	defer f.Close()
	p, err := readSourceConfigIntentFile(ctx, f)
	if err != nil {
		return sourceConfigIntent{}, false, err
	}
	// Reopen through the same held directory after the complete canonical/hash
	// check. A replaced name cannot stand in for the original file descriptor.
	again, err := frozen.Open("intent.json", sourceCatalogMaxBytes)
	if err != nil {
		return p, false, sourceConfigsInvalid()
	}
	defer again.Close()
	a, ea := f.Stat()
	b, eb := again.Stat()
	if ea != nil || eb != nil || !sourceConfigsSameVersion(a, b) {
		return p, false, sourceConfigsInvalid()
	}
	return p, true, nil
}
func (s *Store) writeSourceConfigIntent(ctx context.Context, p sourceConfigIntent) error {
	// Unknown/empty existing component directories are not adopted. Only this
	// newly created directory receives a first immutable intent.
	old, err := privatefile.OpenDirectory(s.root, sourceCatalogIntentDirectory, false)
	if err == nil {
		old.Close()
		return sourceConfigsInvalid()
	}
	if !os.IsNotExist(err) {
		return sourceConfigsInvalid()
	}
	d, err := privatefile.OpenDirectory(s.root, sourceCatalogIntentDirectory, true)
	if err != nil {
		return sourceConfigsInvalid()
	}
	defer d.Close()
	stageName := "incoming-" + uuid.NewString()
	stage, err := d.Child(stageName, true)
	if err != nil {
		return sourceConfigsInvalid()
	}
	defer stage.Close()
	raw, err := jsonio.Bytes(p)
	if err != nil || len(raw) > sourceCatalogMaxBytes {
		return sourceConfigsInvalid()
	}
	_, err = stage.Replace(ctx, "intent.json", bytes.NewReader(raw), sourceCatalogMaxBytes, func(prior *os.File) error {
		if prior != nil {
			return sourceConfigsInvalid()
		}
		return nil
	})
	if err != nil {
		return errors.Join(sourceConfigsInvalid(), ctx.Err())
	}
	f, err := stage.Open("intent.json", sourceCatalogMaxBytes)
	if err != nil {
		return sourceConfigsInvalid()
	}
	defer f.Close()
	stored, err := readSourceConfigIntentFile(ctx, f)
	if err != nil {
		return err
	}
	actual, _ := jsonio.Bytes(stored)
	if !bytes.Equal(actual, raw) {
		return sourceConfigsInvalid()
	}
	// The final intent directory is published EXCL using the shared rooted FD
	// primitive. Failed/uncertain publication retains this owned staging tree.
	if err = d.PublishDirectory(ctx, stageName, "frozen", func() error { return ctx.Err() }); err != nil {
		return sourceConfigsInvalid()
	}
	return nil
}
