package videoresult

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const localPolicy = "local_wav_pcm16_v1"
const localNamePolicy = "source_local_speech_v1"

// LocalExpected is an already observed engine output, not a client pathname.
// This first local policy accepts exactly Source speech.wav, WAV PCM16.
type LocalExpected struct {
	Name     string `json:"name"`
	MIMEType string `json:"mime_type"`
	ByteSize int64  `json:"byte_size"`
	SHA256   string `json:"sha256"`
}

func (x LocalExpected) valid() bool {
	return x.Name == "speech.wav" && x.MIMEType == "audio/wav" && x.ByteSize > 0 && x.ByteSize <= resources.MaxBytes && shaValid(x.SHA256)
}

type localBinding struct {
	Version        int           `json:"version"`
	RootSHA256     string        `json:"root_sha256"`
	RelativeSHA256 string        `json:"relative_sha256"`
	Expected       LocalExpected `json:"expected"`
}

func (b localBinding) valid() bool {
	return b.Version == 1 && shaValid(b.RootSHA256) && b.RelativeSHA256 == digest([]byte("speech.wav")) && b.Expected.valid()
}
func (b localBinding) fingerprint() string { raw, _ := json.Marshal(b); return digest(raw) }

// LocalOriginal is minted only by Stager after checking a server-owned root,
// its named file and the caller's held FD. It grants no task execution authority.
// Close revokes this handle, but never closes the caller's FD or removes files.
type LocalOriginal struct {
	mu                      sync.Mutex
	closed                  bool
	owner                   *Stager
	task, app, rootID, path string
	root                    *os.Root
	dir                     *privatefile.Directory
	file                    *os.File
	rootInfo, info          os.FileInfo
	binding                 localBinding
}

func (*LocalOriginal) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private local speech original>") }
func (*LocalOriginal) MarshalJSON() ([]byte, error) { return nil, problem("private_local_original") }
func (o *LocalOriginal) Close() error {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return nil
	}
	o.closed = true
	var errs []error
	if o.file != nil {
		errs = append(errs, o.file.Close())
	}
	if o.dir != nil {
		errs = append(errs, o.dir.Close())
	}
	if o.root != nil {
		errs = append(errs, o.root.Close())
	}
	return errors.Join(errs...)
}
func sameVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime())
}
func (o *LocalOriginal) checkSource() error {
	path, e := privatefile.CheckRoot(o.path)
	if e != nil || path != o.path {
		return problem("local_source_changed")
	}
	named, e := os.Lstat(o.path)
	if e != nil || !os.SameFile(named, o.rootInfo) {
		return problem("local_source_changed")
	}
	held, e := o.root.Stat(".")
	if e != nil || !os.SameFile(held, o.rootInfo) {
		return problem("local_source_changed")
	}
	f, e := o.dir.Open("speech.wav", resources.MaxBytes)
	if e != nil {
		return problem("local_source_changed")
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !sameVersion(info, o.info) {
		return problem("local_source_changed")
	}
	current, e := o.file.Stat()
	if e != nil || !sameVersion(current, o.info) {
		return problem("local_source_changed")
	}
	return nil
}

// BindLocalOriginal must be called by an owned engine/driver. rootAbs and
// relative must not come from HTTP input or a worker-supplied output path.
// The worker's predetermined output is the only accepted leaf: speech.wav.
func (s *Stager) BindLocalOriginal(ctx context.Context, taskID, applicationID, rootAbs, relative string, fd *os.File, expected LocalExpected, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (*LocalOriginal, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e := s.checkRoot(); e != nil {
		return nil, e
	}
	if !validTask(taskID) || !validApplication(applicationID) || !filepath.IsAbs(rootAbs) || relative != "speech.wav" || fd == nil || !expected.valid() || observe == nil {
		return nil, problem("invalid_local_binding")
	}
	if e := authorize(ctx, auth); e != nil {
		return nil, e
	}
	path, e := privatefile.CheckRoot(rootAbs)
	if e != nil || path != rootAbs {
		return nil, problem("local_source_unavailable")
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		return nil, problem("local_source_unavailable")
	}
	dir, e := privatefile.OpenDirectory(filepath.Dir(path), filepath.Base(path), false)
	if e != nil {
		root.Close()
		return nil, problem("local_source_unavailable")
	}
	file, e := dir.Open(relative, resources.MaxBytes)
	if e != nil {
		dir.Close()
		root.Close()
		return nil, problem("local_source_unavailable")
	}
	o := &LocalOriginal{owner: s, task: taskID, app: applicationID, rootID: s.marker.ID, path: path, root: root, dir: dir, file: file}
	accepted := false
	defer func() {
		if !accepted {
			o.Close()
		}
	}()
	o.rootInfo, e = root.Stat(".")
	if e != nil {
		return nil, problem("local_source_unavailable")
	}
	o.info, e = file.Stat()
	if e != nil {
		return nil, problem("local_source_unavailable")
	}
	caller, e := fd.Stat()
	if e != nil || !sameVersion(caller, o.info) || o.info.Mode().Perm() != 0600 {
		return nil, problem("local_source_changed")
	}
	if e = o.checkSource(); e != nil {
		return nil, e
	}
	resource := protocol.Resource{Name: expected.Name, MIMEType: expected.MIMEType, ByteSize: expected.ByteSize, SHA256: expected.SHA256}
	if _, e = verifyOriginal(ctx, file, resource, auth, mediaPolicy{local: true}); e != nil {
		return nil, e
	}
	if e = o.checkSource(); e != nil {
		return nil, e
	}
	// The binding records hashes, not source paths or filenames. The root path is
	// independently constrained above; this fingerprint is not an authority token.
	rootStat, ok := o.rootInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, problem("local_source_unavailable")
	}
	o.binding = localBinding{Version: 1, RootSHA256: digest([]byte(fmt.Sprintf("%s\x00%d:%d", path, rootStat.Dev, rootStat.Ino))), RelativeSHA256: digest([]byte(relative)), Expected: expected}
	if e = authorize(ctx, auth); e != nil {
		return nil, e
	}
	accepted = true
	return o, nil
}

// MaterializeLocal retains this exact verified FD before using the same single
// publisher as remote results. An existing main receipt never permits recopying
// or rerunning an engine. Recovery has no source-path argument.
func (s *Stager) MaterializeLocal(ctx context.Context, taskID, applicationID string, o *LocalOriginal, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e := s.checkRoot(); e != nil {
		return protocol.Resource{}, e
	}
	if o == nil || observe == nil {
		return protocol.Resource{}, problem("invalid_local_binding")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || o.owner != s || o.rootID != s.marker.ID || o.task != taskID || o.app != applicationID || !o.binding.valid() {
		return protocol.Resource{}, problem("invalid_local_binding")
	}
	if e := authorize(ctx, auth); e != nil {
		return protocol.Resource{}, e
	}
	if r, _, e := s.load(taskID, applicationID); e == nil {
		if r.LocalOriginal == nil || *r.LocalOriginal != o.binding || !validLocalRecord(r) {
			return protocol.Resource{}, problem("staging_binding_conflict")
		}
		return s.recover(ctx, taskID, applicationID, auth, observe)
	} else if !os.IsNotExist(e) {
		return protocol.Resource{}, problem("staging_record_unavailable")
	}
	if e := o.checkSource(); e != nil {
		return protocol.Resource{}, e
	}
	r := record{Version: 1, RootID: s.marker.ID, TaskID: taskID, ApplicationID: applicationID, ResourceID: ResourceID(taskID), URLSHA256: o.binding.fingerprint(), Token: taskID + ".media", Phase: "partial", NamePolicy: localNamePolicy, DownloadPolicy: localPolicy, LocalOriginal: &o.binding}
	prior, e := s.save(ctx, r, nil)
	if e != nil {
		return protocol.Resource{}, e
	}
	out, e := s.root.OpenFile(r.Token, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return protocol.Resource{}, problem("original_already_exists_or_unavailable")
	}
	defer out.Close()
	if e = syncRoot(s.root); e != nil {
		return protocol.Resource{}, e
	}
	if e = observeRecord(r, observe); e != nil {
		return protocol.Resource{}, e
	}
	facts, copyErr := copyLocal(ctx, o, out, auth)
	syncErr := out.Sync()
	closeErr := out.Close()
	r.Download = &facts
	if facts.TransferVerified && syncErr == nil && closeErr == nil {
		r.Phase = "complete"
	}
	durable, cancel := saveContext(ctx)
	next, saveErr := s.save(durable, r, prior)
	cancel()
	observationErr := observeRecord(r, observe)
	if e = errors.Join(copyErr, syncErr, closeErr, saveErr, observationErr); e != nil {
		return protocol.Resource{}, e
	}
	if r.Phase != "complete" {
		return protocol.Resource{}, problem("local_original_incomplete")
	}
	return s.publish(ctx, r, next, auth, observe)
}

func copyLocal(ctx context.Context, o *LocalOriginal, out *os.File, auth func(context.Context) error) (downloadFacts, error) {
	d := downloadFacts{Transport: "local_file", Kind: "audio", MIME: "audio/wav", Extension: ".wav"}
	readHash, writtenHash := sha256.New(), sha256.New()
	var transferErr error
	buf := make([]byte, 64<<10)
	for d.ReadBytes < o.binding.Expected.ByteSize {
		if transferErr = authorize(ctx, auth); transferErr != nil {
			break
		}
		want := min(int64(len(buf)), o.binding.Expected.ByteSize-d.ReadBytes)
		n, e := o.file.ReadAt(buf[:want], d.ReadBytes)
		if n > 0 {
			readHash.Write(buf[:n])
			d.ReadBytes += int64(n)
			w, we := out.Write(buf[:n])
			writtenHash.Write(buf[:w])
			d.WrittenBytes += int64(w)
			if we != nil || w != n {
				transferErr = problem("local_original_write_failed")
				break
			}
		}
		if e != nil {
			transferErr = problem("local_original_read_failed")
			break
		}
		if n == 0 {
			transferErr = problem("local_original_read_failed")
			break
		}
		if transferErr = authorize(ctx, auth); transferErr != nil {
			break
		}
	}
	d.ReadSHA256 = hex.EncodeToString(readHash.Sum(nil))
	d.WrittenSHA256 = hex.EncodeToString(writtenHash.Sum(nil))
	// A late authorization failure cannot erase already complete retained bytes.
	integrity := o.checkSource()
	d.StreamComplete = d.ReadBytes == o.binding.Expected.ByteSize && d.WrittenBytes == d.ReadBytes
	d.MediaValid = validateLocalWAV(out, o.binding.Expected.ByteSize) == nil
	d.TransferVerified = d.StreamComplete && d.MediaValid && integrity == nil && d.ReadSHA256 == o.binding.Expected.SHA256 && d.WrittenSHA256 == d.ReadSHA256
	d.Authorized = transferErr == nil
	if !d.TransferVerified {
		transferErr = errors.Join(transferErr, problem("local_original_integrity"))
	}
	return d, transferErr
}

func validLocalRecord(r record) bool {
	if r.LocalOriginal == nil {
		return r.NamePolicy != localNamePolicy && r.DownloadPolicy != localPolicy && (r.Download == nil || r.Download.Transport != "local_file")
	}
	return r.NamePolicy == localNamePolicy && r.DownloadPolicy == localPolicy && r.Token == r.TaskID+".media" && r.LocalOriginal.valid() && r.URLSHA256 == r.LocalOriginal.fingerprint() && (r.Download == nil || r.Download.Transport == "local_file")
}
func expectedLocalResource(r record) (protocol.Resource, error) {
	if !validLocalRecord(r) || r.LocalOriginal == nil || r.Download == nil {
		return protocol.Resource{}, problem("local_receipt_invalid")
	}
	d := r.Download
	x := r.LocalOriginal.Expected
	if !d.TransferVerified || !d.StreamComplete || !d.MediaValid || d.URL != "" || d.HTTPStatus != 0 || d.Kind != "audio" || d.MIME != x.MIMEType || d.Extension != ".wav" || d.ReadBytes != x.ByteSize || d.WrittenBytes != x.ByteSize || d.ReadSHA256 != x.SHA256 || d.WrittenSHA256 != x.SHA256 {
		return protocol.Resource{}, problem("local_receipt_invalid")
	}
	expected := protocol.Resource{ID: r.ResourceID, Name: x.Name, MIMEType: x.MIMEType, ByteSize: x.ByteSize, SHA256: x.SHA256, ApplicationID: r.ApplicationID}
	if r.Resource != nil && *r.Resource != expected {
		return protocol.Resource{}, problem("resource_binding_conflict")
	}
	return expected, nil
}
