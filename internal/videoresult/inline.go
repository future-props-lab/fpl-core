package videoresult

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

const inlineEncodedLimit int64 = 350 << 20

var inlineMIME = regexp.MustCompile(`^[a-zA-Z0-9!#$&^_.+\-]+/[a-zA-Z0-9!#$&^_.+\-]+$`)

type inlineSession struct {
	stager            *Stager
	task, application string
	authorize         func(context.Context) error
	observe           func(taskstore.ModelObservation) error
}
type inlineRetention struct {
	session   *inlineSession
	candidate inlineRecord
}
type inlineRecord struct {
	Record       record                      `json:"record"`
	SummaryValue videoprovider.InlineSummary `json:"summary"`
}

func (*inlineSession) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "videoresult.InlineSession(private)")
}
func (*inlineSession) MarshalJSON() ([]byte, error) { return nil, problem("private_inline_session") }
func (*inlineRetention) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "videoresult.InlineRetention(private)")
}
func (*inlineRetention) MarshalJSON() ([]byte, error) {
	return nil, problem("private_inline_retention")
}
func (r *inlineRetention) Summary() videoprovider.InlineSummary { return r.candidate.SummaryValue }

// BindInline grants retention, not publishing or task execution. It performs no
// filesystem mutation. Every candidate checks authority and root afresh.
func (s *Stager) BindInline(ctx context.Context, task, application string, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (videoprovider.InlineSink, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e := s.checkRoot(); e != nil {
		return nil, e
	}
	if !validTask(task) || !validApplication(application) || observe == nil {
		return nil, problem("invalid_materialization_binding")
	}
	if e := authorize(ctx, auth); e != nil {
		return nil, e
	}
	return &inlineSession{s, task, application, auth, observe}, nil
}

func (x *inlineSession) RetainInline(ctx context.Context, input io.Reader) (videoprovider.InlineRetention, error) {
	s := x.stager
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e := s.checkRoot(); e != nil {
		return nil, e
	}
	if e := authorize(ctx, x.authorize); e != nil {
		return nil, e
	}
	id, e := uuid.NewRandom()
	if e != nil {
		return nil, problem("inline_original_unavailable")
	}
	token := x.task + ".inline-" + id.String() + ".media"
	f, e := s.root.OpenFile(token, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, problem("inline_original_unavailable")
	}
	defer f.Close()
	r := inlineRecord{Record: record{NamePolicy: "source_mime_subtype_v1", Version: 1, RootID: s.marker.ID, TaskID: x.task, ApplicationID: x.application, ResourceID: ResourceID(x.task), Token: token, Phase: "partial"}}
	if e = syncRoot(s.root); e != nil {
		return nil, e
	}
	if e = s.writeInlineReceipt(r, ".intent.json"); e != nil {
		return nil, e
	}
	if e = x.observeInline(r); e != nil {
		return nil, e
	}
	if e = authorize(ctx, x.authorize); e != nil {
		return nil, e
	}
	d, summary, decodeErr := decodeInline(ctx, input, &boundedStagingWriter{file: f}, x.authorize)
	summary.RetentionID = id.String()
	r.Record.URLSHA256 = summary.SourceSHA256
	r.Record.Download = &d
	r.SummaryValue = summary
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil || closeErr != nil {
		r.SummaryValue.Complete = false
		r.Record.Download.TransferVerified = false
	}
	// A complete candidate still has no provider-selected publication authority.
	if r.SummaryValue.Complete {
		r.Record.Phase = "complete"
	}
	retention := &inlineRetention{session: x, candidate: r}
	if e = s.saveInline(ctx, r); e != nil {
		retention.candidate.SummaryValue.Complete = false
		return retention, e
	}
	if e = x.observeInline(r); e != nil {
		return retention, e
	}
	if decodeErr != nil || syncErr != nil || closeErr != nil {
		return retention, problem("inline_result_incomplete")
	}
	if e = authorize(ctx, x.authorize); e != nil {
		return retention, e
	}
	return retention, nil
}
func (s *Stager) saveInline(ctx context.Context, r inlineRecord) error {
	return s.writeInlineReceipt(r, ".json")
}
func (s *Stager) writeInlineReceipt(r inlineRecord, suffix string) error {
	if e := s.checkRoot(); e != nil {
		return e
	}
	raw, e := json.Marshal(r)
	if e != nil || len(raw) > recordLimit {
		return problem("inline_receipt_invalid")
	}
	f, e := s.root.OpenFile(strings.TrimSuffix(r.Record.Token, ".media")+suffix, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return problem("inline_receipt_unconfirmed")
	}
	_, writeErr := f.Write(raw)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return problem("inline_receipt_unconfirmed")
	}
	return syncRoot(s.root)
}
func (x *inlineSession) observeInline(r inlineRecord) error {
	raw, e := json.Marshal(struct {
		Candidate inlineRecord `json:"video_inline_candidate"`
	}{r})
	if e != nil || len(raw) > recordLimit {
		return problem("inline_receipt_invalid")
	}
	if x.observe(taskstore.ModelObservation{Private: raw}) != nil {
		return problem("result_observation_unconfirmed")
	}
	return nil
}

func (s *Stager) MaterializeInline(ctx context.Context, task, application string, result videoprovider.InlineResult, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e := s.checkRoot(); e != nil {
		return protocol.Resource{}, e
	}
	if e := authorize(ctx, auth); e != nil {
		return protocol.Resource{}, e
	}
	var held *inlineRetention
	if e := result.Use(func(value videoprovider.InlineRetention) error {
		var ok bool
		held, ok = value.(*inlineRetention)
		if !ok || held.session == nil || held.session.stager != s || held.session.task != task || held.session.application != application {
			return problem("inline_binding_conflict")
		}
		return nil
	}); e != nil {
		return protocol.Resource{}, problem("inline_binding_conflict")
	}
	return s.recoverSelectedInline(ctx, task, application, held.candidate.SummaryValue, auth, observe)
}

// RecoverSelectedInline accepts only an owner-verified selected completed
// ModelEvidence summary. It must never be exposed as an HTTP/payload authority.
// No discovery, network lookup, new execution, or candidate guessing occurs.
func (s *Stager) RecoverSelectedInline(ctx context.Context, task, application string, expected videoprovider.InlineSummary, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.recoverSelectedInline(ctx, task, application, expected, auth, observe)
}
func (s *Stager) recoverSelectedInline(ctx context.Context, task, application string, expected videoprovider.InlineSummary, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	if e := s.checkRoot(); e != nil {
		return protocol.Resource{}, e
	}
	if !validTask(task) || !validApplication(application) || !validTask(expected.RetentionID) || !expected.Complete || !shaValid(expected.SourceSHA256) || !shaValid(expected.DecodedSHA256) || observe == nil {
		return protocol.Resource{}, problem("inline_binding_conflict")
	}
	if e := authorize(ctx, auth); e != nil {
		return protocol.Resource{}, e
	}
	token := task + ".inline-" + expected.RetentionID + ".media"
	f, e := s.dir.Open(strings.TrimSuffix(token, ".media")+".json", recordLimit)
	if e != nil {
		return protocol.Resource{}, problem("inline_receipt_unavailable")
	}
	raw, e := io.ReadAll(f)
	info, statErr := f.Stat()
	f.Close()
	var disk inlineRecord
	if e != nil || statErr != nil || info.Mode().Perm() != 0600 || decode(raw, &disk) != nil {
		return protocol.Resource{}, problem("inline_receipt_invalid")
	}
	r := disk.Record
	if disk.SummaryValue != expected || r.Version != 1 || r.RootID != s.marker.ID || r.TaskID != task || r.ApplicationID != application || r.ResourceID != ResourceID(task) || r.Token != token || r.URLSHA256 != expected.SourceSHA256 || r.Phase != "complete" || r.Resource != nil || r.Download == nil || r.Download.Transport != "data_uri" || r.Download.MIME != expected.MIME || r.Download.WrittenBytes != expected.DecodedBytes || r.Download.WrittenSHA256 != expected.DecodedSHA256 || expected.EncodedBytes < 0 || expected.EncodedBytes > inlineEncodedLimit {
		return protocol.Resource{}, problem("inline_binding_conflict")
	}
	resource, e := expectedResource(r)
	if e != nil {
		return protocol.Resource{}, e
	}
	// Verify the sole original before adopting a candidate as the main record.
	original, e := s.dir.Open(token, resources.MaxBytes)
	if e != nil {
		return protocol.Resource{}, problem("original_unavailable")
	}
	_, e = verifyOriginal(ctx, original, resource, auth, mediaPolicy{inline: true})
	original.Close()
	if e != nil {
		return protocol.Resource{}, e
	}
	existing, _, e := s.load(task, application)
	if e == nil {
		if existing.Token != token || existing.URLSHA256 != r.URLSHA256 {
			return protocol.Resource{}, problem("staging_binding_conflict")
		}
		return s.recover(ctx, task, application, auth, observe)
	}
	if !os.IsNotExist(e) {
		return protocol.Resource{}, problem("staging_record_unavailable")
	}
	prior, e := s.save(ctx, r, nil)
	if e != nil {
		return protocol.Resource{}, e
	}
	return s.publish(ctx, r, prior, auth, observe)
}

func inlineToken(task, token string) bool {
	prefix := task + ".inline-"
	return strings.HasPrefix(token, prefix) && strings.HasSuffix(token, ".media") && validTask(strings.TrimSuffix(strings.TrimPrefix(token, prefix), ".media"))
}

// No URI text is retained in receipts. The source hash binds the exact unescaped
// URI, while read/written hashes bind the decoded original, including partials.
func decodeInline(ctx context.Context, input io.Reader, output io.Writer, auth func(context.Context) error) (downloadFacts, videoprovider.InlineSummary, error) {
	d := downloadFacts{Transport: "data_uri", Kind: "inline"}
	summary := videoprovider.InlineSummary{}
	sourceHash := sha256.New()
	r := bufio.NewReaderSize(io.TeeReader(input, sourceHash), 64<<10)
	var header strings.Builder
	var problemErr error
	for {
		b, e := r.ReadByte()
		if e != nil {
			problemErr = problem("inline_header_invalid")
			break
		}
		if b == ',' {
			break
		}
		if header.Len() >= 2<<20 {
			problemErr = problem("inline_header_limit")
			break
		}
		header.WriteByte(b)
	}
	h := header.String()
	if problemErr == nil && (!strings.HasPrefix(h, "data:") || !strings.Contains(h, ";base64")) {
		problemErr = problem("inline_header_invalid")
	}
	if len(h) >= 5 {
		d.MIME = strings.SplitN(h[5:], ";", 2)[0]
	}
	if len(d.MIME) > 160 || !inlineMIME.MatchString(d.MIME) {
		problemErr = problem("inline_mime_invalid")
		d.MIME = ""
	}
	if d.MIME != "" {
		d.Extension = "." + strings.SplitN(d.MIME, "/", 2)[1]
	}
	checked := &base64Input{input: r, ctx: ctx, auth: auth}
	decodedHash, writtenHash := sha256.New(), sha256.New()
	if problemErr == nil {
		decoder := base64.NewDecoder(base64.StdEncoding, checked)
		buffer := make([]byte, 64<<10)
		for {
			n, e := decoder.Read(buffer)
			if n > 0 {
				d.ReadBytes += int64(n)
				decodedHash.Write(buffer[:n])
				if d.ReadBytes > resources.MaxBytes {
					problemErr = problem("result_size_limit")
					break
				}
				w, we := output.Write(buffer[:n])
				d.WrittenBytes += int64(w)
				writtenHash.Write(buffer[:w])
				if we != nil || w != n {
					problemErr = problem("inline_write_incomplete")
					break
				}
			}
			if e == io.EOF {
				d.StreamComplete = true
				break
			}
			if e != nil {
				problemErr = problem("inline_encoding_invalid")
				break
			}
		}
	}
	// Drain the one bounded JSON string so protocol parsing can retain its actual
	// terminal status even when the candidate is unusable. No extra bytes are saved.
	if _, e := io.Copy(io.Discard, checked); e != nil && problemErr == nil {
		problemErr = problem("inline_encoding_invalid")
	}
	d.ReadSHA256 = hex.EncodeToString(decodedHash.Sum(nil))
	d.WrittenSHA256 = hex.EncodeToString(writtenHash.Sum(nil))
	d.MediaValid = problemErr == nil
	d.Authorized = authorize(ctx, auth) == nil
	d.TransferVerified = problemErr == nil && d.StreamComplete && d.ReadBytes == d.WrittenBytes
	summary = videoprovider.InlineSummary{DecodedSHA256: d.WrittenSHA256, SourceSHA256: hex.EncodeToString(sourceHash.Sum(nil)), MIME: d.MIME, EncodedBytes: checked.count, DecodedBytes: d.WrittenBytes, Complete: d.TransferVerified}
	if !d.Authorized && problemErr == nil {
		problemErr = problem("result_authorization_unavailable")
	}
	return d, summary, problemErr
}

// Go's StdEncoding accepts non-zero pad bits like Python validate=True, but
// silently ignores CR/LF. Reject those explicitly rather than using Strict().
type base64Input struct {
	input     io.Reader
	ctx       context.Context
	auth      func(context.Context) error
	count     int64
	checkedAt int64
	checked   bool
}

func (r *base64Input) Read(p []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, problem("result_authorization_unavailable")
	}
	if !r.checked || r.count-r.checkedAt >= 64<<10 {
		if e := authorize(r.ctx, r.auth); e != nil {
			return 0, e
		}
		r.checked = true
		r.checkedAt = r.count
	}
	n, e := r.input.Read(p)
	r.count += int64(n)
	if r.count > inlineEncodedLimit {
		return 0, problem("inline_encoded_limit")
	}
	for _, b := range p[:n] {
		if b == '\r' || b == '\n' || b >= 128 {
			return 0, problem("inline_encoding_invalid")
		}
	}
	return n, e
}
