package videoresult

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Materialize can download once for a new task binding. Any existing receipt,
// including partial/downloading, disables network continuation; use Recover.
func (s *Stager) Materialize(ctx context.Context, taskID, applicationID, privateURL string, authorizeNow func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	return s.materialize(ctx, taskID, applicationID, privateURL, authorizeNow, observe, false)
}

// MaterializeMedia follows Source models.generate's generic supported-media
// HTTPS branch. Its persistent policy is independently verified on recovery.
func (s *Stager) MaterializeMedia(ctx context.Context, taskID, applicationID, privateURL string, authorizeNow func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	return s.materialize(ctx, taskID, applicationID, privateURL, authorizeNow, observe, true)
}
func (s *Stager) materialize(ctx context.Context, taskID, applicationID, privateURL string, authorizeNow func(context.Context) error, observe func(taskstore.ModelObservation) error, media bool) (protocol.Resource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e := s.checkRoot(); e != nil {
		return protocol.Resource{}, e
	}
	if !validTask(taskID) || !validApplication(applicationID) || privateURL == "" || len(privateURL) > 16384 || observe == nil {
		return protocol.Resource{}, problem("invalid_materialization_binding")
	}
	if e := authorize(ctx, authorizeNow); e != nil {
		return protocol.Resource{}, e
	}
	existing, _, e := s.load(taskID, applicationID)
	if e == nil {
		if existing.URLSHA256 != digest([]byte(privateURL)) || (existing.DownloadPolicy == "media_any") != media {
			return protocol.Resource{}, problem("staging_binding_conflict")
		}
		return s.recover(ctx, taskID, applicationID, authorizeNow, observe)
	}
	if !os.IsNotExist(e) {
		return protocol.Resource{}, problem("staging_record_unavailable")
	}
	r := record{NamePolicy: "source_mime_subtype_v1", Version: 1, RootID: s.marker.ID, TaskID: taskID, ApplicationID: applicationID, ResourceID: ResourceID(taskID), URLSHA256: digest([]byte(privateURL)), Token: taskID + ".media", Phase: "downloading"}
	if media {
		r.DownloadPolicy = "media_any"
	}
	prior, e := s.save(ctx, r, nil)
	if e != nil {
		return protocol.Resource{}, e
	}
	output, e := s.root.OpenFile(r.Token, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return protocol.Resource{}, problem("original_already_exists_or_unavailable")
	}
	defer output.Close()
	if e = syncRoot(s.root); e != nil {
		return protocol.Resource{}, e
	}
	if e = observeRecord(r, observe); e != nil {
		return protocol.Resource{}, e
	}
	if e = authorize(ctx, authorizeNow); e != nil {
		return protocol.Resource{}, e
	}
	download := s.download
	if media {
		download = s.downloadMedia
	}
	downloaded, downloadErr := download(ctx, privateURL, &boundedStagingWriter{file: output}, authorizeNow)
	syncErr := output.Sync()
	closeErr := output.Close()
	r.Download = &downloaded
	r.Phase = "partial"
	// Complete is only a retained transfer claim. Recover reopens and fully hashes
	// the original; this does not create task success or permission to execute.
	if downloadErr == nil && syncErr == nil && closeErr == nil && downloaded.TransferVerified && downloaded.StreamComplete && downloaded.MediaValid && downloaded.Authorized && (downloaded.Kind == "video" || media && contains(downloaded.Kind, "image", "audio")) && downloaded.ReadBytes == downloaded.WrittenBytes && downloaded.ReadSHA256 == downloaded.WrittenSHA256 {
		r.Phase = "complete"
	}
	durable, cancel := saveContext(ctx)
	next, saveErr := s.save(durable, r, prior)
	cancel()
	observeErr := observeRecord(r, observe)
	if saveErr != nil {
		return protocol.Resource{}, saveErr
	}
	if observeErr != nil {
		return protocol.Resource{}, observeErr
	}
	if downloadErr != nil || syncErr != nil || closeErr != nil || r.Phase != "complete" {
		return protocol.Resource{}, problem("result_download_incomplete")
	}
	return s.publish(ctx, r, next, authorizeNow, observe)
}

// Recover has no URL or downloader argument. It can make a first local publish
// only for complete/never-issued bytes; once Put was started, it only reads the
// existing library receipt. Missing acknowledgements never authorize another Put.
func (s *Stager) Recover(ctx context.Context, taskID, applicationID string, authorizeNow func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.recover(ctx, taskID, applicationID, authorizeNow, observe)
}
func (s *Stager) recover(ctx context.Context, taskID, applicationID string, authorizeNow func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	if e := s.checkRoot(); e != nil {
		return protocol.Resource{}, e
	}
	if !validTask(taskID) || !validApplication(applicationID) || observe == nil {
		return protocol.Resource{}, problem("invalid_materialization_binding")
	}
	if e := authorize(ctx, authorizeNow); e != nil {
		return protocol.Resource{}, e
	}
	r, raw, e := s.load(taskID, applicationID)
	if e != nil {
		return protocol.Resource{}, problem("staging_record_unavailable")
	}
	if !contains(r.Phase, "complete", "publication_started", "published") {
		return protocol.Resource{}, problem("local_result_incomplete")
	}
	return s.publish(ctx, r, raw, authorizeNow, observe)
}
func expectedResource(r record) (protocol.Resource, error) {
	if r.LocalOriginal != nil || r.NamePolicy == localNamePolicy || r.DownloadPolicy == localPolicy || r.Download != nil && r.Download.Transport == "local_file" {
		return expectedLocalResource(r)
	}
	if r.Download == nil {
		return protocol.Resource{}, problem("download_receipt_invalid")
	}
	d := r.Download
	if !d.TransferVerified || !d.StreamComplete || !d.MediaValid || (!d.Authorized && d.Transport != "data_uri") || (d.Kind != "video" && !(d.Transport == "data_uri" && d.Kind == "inline") && !(d.Transport == "media_any" && contains(d.Kind, "image", "audio"))) || d.WrittenBytes < 0 || (d.WrittenBytes == 0 && d.Transport != "data_uri") || d.WrittenBytes > resources.MaxBytes || d.ReadBytes != d.WrittenBytes || d.ReadSHA256 != d.WrittenSHA256 || !shaValid(d.WrittenSHA256) {
		return protocol.Resource{}, problem("download_receipt_invalid")
	}
	name := "video-" + r.TaskID + d.Extension
	if d.Transport == "data_uri" {
		if r.DownloadPolicy != "" || d.URL != "" || !inlineMIME.MatchString(d.MIME) || len(d.MIME) > 160 || d.Extension != "."+strings.SplitN(d.MIME, "/", 2)[1] {
			return protocol.Resource{}, problem("download_receipt_invalid")
		}
		name = "generated" + d.Extension
	} else if d.Transport == "media_any" {
		if r.DownloadPolicy != "media_any" || !inlineMIME.MatchString(d.MIME) || len(d.MIME) > 160 || !contains(d.Kind, "image", "audio", "video") {
			return protocol.Resource{}, problem("download_receipt_invalid")
		}
		name = "generated." + strings.SplitN(d.MIME, "/", 2)[1]
	} else if d.Transport != "" || r.DownloadPolicy != "" || d.MIME == "video/mp4" && d.Extension != ".mp4" || d.MIME == "video/quicktime" && d.Extension != ".mov" || d.MIME == "video/webm" && d.Extension != ".webm" || !contains(d.MIME, "video/mp4", "video/quicktime", "video/webm") {
		return protocol.Resource{}, problem("download_receipt_invalid")
	}
	if r.NamePolicy != "" && r.NamePolicy != "source_mime_subtype_v1" {
		return protocol.Resource{}, problem("name_policy_invalid")
	}
	if r.NamePolicy == "source_mime_subtype_v1" {
		name = "generated." + strings.SplitN(d.MIME, "/", 2)[1]
	} else if r.Resource != nil {
		name = r.Resource.Name
	}
	expected := protocol.Resource{ID: r.ResourceID, Name: name, MIMEType: d.MIME, ByteSize: d.WrittenBytes, ApplicationID: r.ApplicationID, SHA256: d.WrittenSHA256}
	if r.Resource != nil && *r.Resource != expected {
		return protocol.Resource{}, problem("resource_binding_conflict")
	}
	return expected, nil
}
func shaValid(s string) bool {
	if len(s) != 64 {
		return false
	}
	raw, e := hex.DecodeString(s)
	return e == nil && hex.EncodeToString(raw) == s
}
func (s *Stager) publish(ctx context.Context, r record, prior []byte, authorizeNow func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	expected, e := expectedResource(r)
	if e != nil {
		return protocol.Resource{}, e
	}
	if e = authorize(ctx, authorizeNow); e != nil {
		return protocol.Resource{}, e
	}
	original, e := s.dir.Open(r.Token, resources.MaxBytes)
	if e != nil {
		return protocol.Resource{}, problem("original_unavailable")
	}
	defer original.Close()
	version, e := verifyOriginal(ctx, original, expected, authorizeNow, mediaPolicy{inline: r.Download.Transport == "data_uri", generic: r.Download.Transport == "media_any", local: r.Download.Transport == "local_file", kind: r.Download.Kind, extension: r.Download.Extension})
	if e != nil {
		return protocol.Resource{}, e
	}
	if e = observeRecord(r, observe); e != nil {
		return protocol.Resource{}, e
	}
	if e = s.checkRoot(); e != nil {
		return protocol.Resource{}, e
	}
	if e = authorize(ctx, authorizeNow); e != nil {
		return protocol.Resource{}, e
	}
	got, lookupErr := s.lookup(ctx, expected)
	if lookupErr == nil {
		return s.confirm(ctx, r, prior, got, authorizeNow, observe)
	}
	if r.Phase != "complete" || !notFound(lookupErr) {
		return protocol.Resource{}, problem("resource_acknowledgement_unconfirmed")
	}
	r.Phase = "publication_started"
	prior, e = s.save(ctx, r, prior)
	if e != nil {
		return protocol.Resource{}, e
	}
	if e = observeRecord(r, observe); e != nil {
		return protocol.Resource{}, e
	}
	if e = authorize(ctx, authorizeNow); e != nil {
		return protocol.Resource{}, e
	}
	guarded := &verifiedReader{ctx: ctx, file: original, before: version, expected: expected, authorize: authorizeNow, hash: sha256.New()}
	put, putErr := s.resources.Put(ctx, guarded, expected.Name, expected.MIMEType, expected.ApplicationID, expected.ID)
	// Regardless of Put's acknowledgement, the immutable resource provider must
	// prove the exact full receipt/content. No second Put occurs on this path.
	if putErr == nil && (put != expected || !guarded.finished) {
		return protocol.Resource{}, problem("resource_acknowledgement_unconfirmed")
	}
	got, lookupErr = s.lookup(ctx, expected)
	if lookupErr != nil {
		return protocol.Resource{}, problem("resource_acknowledgement_unconfirmed")
	}
	return s.confirm(ctx, r, prior, got, authorizeNow, observe)
}
func notFound(e error) bool { var f *fault.Error; return errors.As(e, &f) && f.Code == "not_found" }
func (s *Stager) lookup(ctx context.Context, expected protocol.Resource) (protocol.Resource, error) {
	f, got, e := s.resources.Content(ctx, expected.ID)
	if e != nil {
		if f != nil {
			f.Close()
		}
		return protocol.Resource{}, e
	}
	if f == nil {
		return protocol.Resource{}, problem("resource_acknowledgement_unconfirmed")
	}
	defer f.Close()
	if got != expected {
		return protocol.Resource{}, problem("resource_binding_conflict")
	}
	hash := sha256.New()
	n, e := io.Copy(hash, io.LimitReader(f, resources.MaxBytes+1))
	if e != nil || n != expected.ByteSize || hex.EncodeToString(hash.Sum(nil)) != expected.SHA256 {
		return protocol.Resource{}, problem("resource_content_unconfirmed")
	}
	return got, nil
}
func (s *Stager) confirm(ctx context.Context, r record, prior []byte, got protocol.Resource, authorizeNow func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	r.Phase = "published"
	r.Resource = &got
	durable, cancel := saveContext(ctx)
	_, saveErr := s.save(durable, r, prior)
	cancel()
	observeErr := observeRecord(r, observe)
	if saveErr != nil {
		return protocol.Resource{}, saveErr
	}
	if observeErr != nil {
		return protocol.Resource{}, observeErr
	}
	if e := s.checkRoot(); e != nil {
		return protocol.Resource{}, e
	}
	if e := authorize(ctx, authorizeNow); e != nil {
		return protocol.Resource{}, e
	}
	return got, nil
}
func verifyOriginal(ctx context.Context, f *os.File, expected protocol.Resource, authorizeNow func(context.Context) error, policy ...mediaPolicy) (os.FileInfo, error) {
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Mode().Perm() != 0600 || before.Size() != expected.ByteSize {
		return nil, problem("original_integrity")
	}
	h := sha256.New()
	head := make([]byte, 512)
	n, e := f.Read(head)
	if e != nil && e != io.EOF {
		return nil, problem("original_integrity")
	}
	head = head[:n]
	if len(policy) > 0 && policy[0].local {
		if expected.MIMEType != "audio/wav" || expected.Name != "speech.wav" || validateLocalWAV(f, expected.ByteSize) != nil {
			return nil, problem("original_media_invalid")
		}
	} else if len(policy) > 0 && policy[0].inline {
		// Source data URI resources validate MIME syntax and size, not magic.
	} else if len(policy) > 0 && policy[0].generic {
		kind, mime, ext := videoprovider.GeneratedMediaType(head, expected.MIMEType)
		if kind == "" || kind != policy[0].kind || mime != expected.MIMEType || ext != policy[0].extension {
			return nil, problem("original_media_invalid")
		}
	} else if expected.MIMEType == "video/webm" {
		if !strings.HasPrefix(string(head), "\x1aE\xdf\xa3") {
			return nil, problem("original_media_invalid")
		}
	} else if len(head) <= 4 || !strings.Contains(string(head[4:min(len(head), 16)]), "ftyp") {
		return nil, problem("original_media_invalid")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return nil, problem("original_integrity")
	}
	guard := &verifiedReader{ctx: ctx, file: f, before: before, expected: expected, authorize: authorizeNow, hash: h}
	if _, e = io.Copy(io.Discard, guard); e != nil || !guard.finished {
		return nil, problem("original_integrity")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return nil, problem("original_integrity")
	}
	return before, nil
}

type mediaPolicy struct {
	inline, generic, local bool
	kind, extension        string
}
