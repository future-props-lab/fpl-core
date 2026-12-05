package speechinstall

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
)

type pinnedInput struct {
	relative string
	file     *os.File
	info     os.FileInfo
	sha      string
}
type engineInputs struct {
	operation *Operation
	files     []pinnedInput
	metadata  []localspeech.EngineArtifact
}

func (e *engineInputs) Close() error {
	if e == nil {
		return nil
	}
	var result error
	for _, f := range e.files {
		result = errors.Join(result, f.file.Close())
	}
	e.files = nil
	return result
}
func (e *engineInputs) check() error {
	if e == nil || len(e.files) == 0 {
		return problem("install_engine_unavailable")
	}
	if err := e.operation.check(); err != nil {
		return err
	}
	for _, f := range e.files {
		named, err := e.operation.root.Lstat(f.relative)
		held, he := f.file.Stat()
		if err != nil || he != nil || !sameVersion(named, f.info) || !sameVersion(held, f.info) {
			return problem("install_engine_changed")
		}
	}
	return nil
}

// copyEngine binds shipped code to the existing compiled-in Source inventory.
// The source code directory need not be private, but every component must be
// non-linked and every byte must match before a private copy can be executed.
func (o *Operation) copyEngine(ctx context.Context, engineRoot string, scope Scope) (*engineInputs, error) {
	if e := check(ctx, scope); e != nil {
		return nil, e
	}
	if e := o.check(); e != nil {
		return nil, e
	}
	canonical, e := filepath.EvalSymlinks(engineRoot)
	if e != nil || !filepath.IsAbs(engineRoot) || canonical != engineRoot {
		return nil, problem("install_engine_root_invalid")
	}
	source, e := os.OpenRoot(engineRoot)
	if e != nil {
		return nil, problem("install_engine_root_invalid")
	}
	defer source.Close()
	info, e := source.Stat(".")
	if e != nil {
		return nil, problem("install_engine_root_invalid")
	}
	metadata, e := o.store.engineFiles()
	if e != nil || len(metadata) == 0 || len(metadata) > 16 {
		return nil, problem("install_engine_manifest_invalid")
	}
	var total int64
	seen := map[string]bool{}
	inputs := []*os.File{}
	defer func() {
		for _, f := range inputs {
			f.Close()
		}
	}()
	for _, f := range metadata {
		relative, e := tarName(f.Relative)
		if e != nil || relative == "" || relative != f.Relative || seen[archiveFold(relative)] || f.Size <= 0 || f.Size > 8<<20 || !validSHA(f.SHA256) {
			return nil, problem("install_engine_manifest_invalid")
		}
		seen[archiveFold(relative)] = true
		total += f.Size
		if total > 32<<20 {
			return nil, problem("install_engine_manifest_invalid")
		}
		file, e := openCodeFile(source, relative)
		if e != nil {
			return nil, e
		}
		inputs = append(inputs, file)
		before, e := file.Stat()
		if e != nil || before.Size() != f.Size {
			return nil, problem("install_engine_file_invalid")
		}
		digest, e := copyHash(ctx, io.NewSectionReader(file, 0, f.Size), io.Discard, f.Size, scope)
		after, ae := file.Stat()
		if e != nil || ae != nil || !sameVersion(before, after) || digest != f.SHA256 {
			return nil, problem("install_engine_integrity")
		}
	}
	if e = check(ctx, scope); e != nil {
		return nil, e
	}
	named, e := os.Lstat(engineRoot)
	if e != nil || !os.SameFile(info, named) {
		return nil, problem("install_engine_root_changed")
	}
	if e = o.root.Mkdir("engine", 0700); e != nil {
		return nil, problem("install_engine_exists")
	}
	root, e := o.root.OpenRoot("engine")
	if e != nil {
		return nil, problem("install_engine_unconfirmed")
	}
	defer root.Close()
	result := &engineInputs{operation: o, metadata: metadata}
	accepted := false
	defer func() {
		if !accepted {
			result.Close()
		}
	}()
	for i, f := range metadata {
		parent := path.Dir(f.Relative)
		if parent != "." {
			if e = root.MkdirAll(parent, 0700); e != nil {
				return nil, problem("install_engine_unconfirmed")
			}
		}
		before, e := inputs[i].Stat()
		if e != nil {
			return nil, problem("install_engine_changed")
		}
		out, e := root.OpenFile(f.Relative, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, problem("install_engine_unconfirmed")
		}
		digest, ce := copyHash(ctx, io.NewSectionReader(inputs[i], 0, f.Size), out, f.Size, scope)
		se := out.Sync()
		closeErr := out.Close()
		after, ae := inputs[i].Stat()
		named, ne := source.Lstat(f.Relative)
		if ce != nil || se != nil || closeErr != nil || ae != nil || ne != nil || !sameVersion(before, after) || !sameVersion(before, named) || digest != f.SHA256 {
			return nil, problem("install_engine_changed")
		}
		held, e := root.Open(f.Relative)
		if e != nil {
			return nil, problem("install_engine_unconfirmed")
		}
		actual, e := held.Stat()
		if e != nil {
			held.Close()
			return nil, problem("install_engine_unconfirmed")
		}
		result.files = append(result.files, pinnedInput{"engine/" + f.Relative, held, actual, f.SHA256})
		if parent != "." {
			dir, e := root.Open(parent)
			if e != nil {
				return nil, problem("install_engine_unconfirmed")
			}
			e = dir.Sync()
			dir.Close()
			if e != nil {
				return nil, problem("install_engine_unconfirmed")
			}
		}
	}
	if e = syncRoot(root); e != nil {
		return nil, problem("install_engine_unconfirmed")
	}
	if e = syncRoot(o.root); e != nil {
		return nil, problem("install_engine_unconfirmed")
	}
	if e = result.check(); e != nil {
		return nil, e
	}
	accepted = true
	return result, nil
}
func openCodeFile(root *os.Root, relative string) (*os.File, error) {
	parts := strings.Split(relative, "/")
	for i := range parts {
		info, e := root.Lstat(strings.Join(parts[:i+1], "/"))
		if e != nil || info.Mode()&os.ModeSymlink != 0 || i < len(parts)-1 && !info.IsDir() {
			return nil, problem("install_engine_link")
		}
	}
	f, e := root.Open(relative)
	if e != nil {
		return nil, problem("install_engine_unavailable")
	}
	info, e := f.Stat()
	named, ne := root.Lstat(relative)
	if e != nil || ne != nil || !info.Mode().IsRegular() || !sameVersion(info, named) {
		f.Close()
		return nil, problem("install_engine_changed")
	}
	return f, nil
}
