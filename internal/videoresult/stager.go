// Package videoresult owns private, subordinate staging receipts for a model
// result. Task authority, issued evidence and final outcomes stay with ModelOwner.
package videoresult

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

const markerName = ".video-results-v1.json"
const recordLimit = 128 << 10

type Resources interface {
	Put(context.Context, io.Reader, string, string, string, string) (protocol.Resource, error)
	Content(context.Context, string) (*os.File, protocol.Resource, error)
}
type rootMarker struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
}
type Stager struct {
	mu            sync.RWMutex
	path          string
	root          *os.Root
	dir           *privatefile.Directory
	info          os.FileInfo
	marker        rootMarker
	resources     Resources
	download      func(context.Context, string, io.Writer, func(context.Context) error) (downloadFacts, error)
	downloadMedia func(context.Context, string, io.Writer, func(context.Context) error) (downloadFacts, error)
	closed        bool
}

func (*Stager) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "videoresult.Stager(private)") }
func (*Stager) MarshalJSON() ([]byte, error) { return nil, problem("private_stager") }
func problem(code string) error {
	return fault.New(409, code, "视频结果暂存或发布尚未获得完整确认")
}
func ResourceID(taskID string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("fpl-core/model-video-result/v1/"+taskID)).String()
}
func validTask(id string) bool {
	v, e := uuid.Parse(id)
	return e == nil && v.String() == id && v != uuid.Nil
}
func validApplication(id string) bool {
	return utf8.ValidString(id) && utf8.RuneCountInString(id) > 0 && utf8.RuneCountInString(id) <= 100 && !strings.ContainsRune(id, 0)
}

// Initialize is explicit and exclusive. It never adopts even an empty existing
// directory. Open never creates a missing profile/staging root.
func Initialize(root string, library Resources) (*Stager, error) {
	parent, e := privatefile.CheckRoot(filepath.Dir(root))
	if e != nil || library == nil {
		return nil, problem("invalid_staging_root")
	}
	absolute, e := filepath.Abs(root)
	if e != nil || filepath.Dir(absolute) != parent {
		return nil, problem("invalid_staging_root")
	}
	if e = os.Mkdir(absolute, 0700); e != nil {
		return nil, problem("staging_root_exists_or_unavailable")
	}
	held, e := os.OpenRoot(absolute)
	if e != nil {
		return nil, problem("staging_root_unavailable")
	}
	defer held.Close()
	id, e := uuid.NewRandom()
	if e != nil {
		return nil, problem("staging_root_unavailable")
	}
	raw, _ := json.Marshal(rootMarker{1, id.String()})
	file, e := held.OpenFile(markerName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, problem("staging_root_unavailable")
	}
	_, writeErr := file.Write(raw)
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return nil, problem("staging_root_unconfirmed")
	}
	if e = syncRoot(held); e != nil {
		return nil, e
	}
	parentFD, e := os.Open(parent)
	if e != nil {
		return nil, problem("staging_root_unconfirmed")
	}
	syncParent := parentFD.Sync()
	parentFD.Close()
	if syncParent != nil {
		return nil, problem("staging_root_unconfirmed")
	}
	return Open(absolute, library)
}
func Open(root string, library Resources) (*Stager, error) {
	path, e := privatefile.CheckRoot(root)
	if e != nil || library == nil {
		return nil, problem("staging_root_unavailable")
	}
	held, e := os.OpenRoot(path)
	if e != nil {
		return nil, problem("staging_root_unavailable")
	}
	dir, e := privatefile.OpenDirectory(filepath.Dir(path), filepath.Base(path), false)
	if e != nil {
		held.Close()
		return nil, problem("staging_root_unavailable")
	}
	s := &Stager{path: path, root: held, dir: dir, resources: library, download: downloadPrivate, downloadMedia: downloadAllMedia}
	s.info, e = held.Stat(".")
	if e != nil {
		s.Close()
		return nil, problem("staging_root_unavailable")
	}
	f, e := dir.Open(markerName, 4096)
	if e != nil {
		s.Close()
		return nil, problem("staging_root_unregistered")
	}
	raw, e := io.ReadAll(f)
	info, statErr := f.Stat()
	f.Close()
	other, openErr := held.Open(markerName)
	if openErr != nil {
		s.Close()
		return nil, problem("staging_root_changed")
	}
	otherInfo, otherErr := other.Stat()
	other.Close()
	if e != nil || statErr != nil || otherErr != nil || !os.SameFile(info, otherInfo) || info.Mode().Perm() != 0600 || decode(raw, &s.marker) != nil || s.marker.Version != 1 || !validTask(s.marker.ID) {
		s.Close()
		return nil, problem("staging_root_unregistered")
	}
	if e = s.checkRoot(); e != nil {
		s.Close()
		return nil, e
	}
	return s, nil
}
func (s *Stager) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	dirErr, rootErr := s.dir.Close(), s.root.Close()
	if dirErr != nil || rootErr != nil {
		return problem("staging_close_unconfirmed")
	}
	return nil
}
func (s *Stager) checkRoot() error {
	if s.closed {
		return problem("staging_closed")
	}
	path, e := privatefile.CheckRoot(s.path)
	if e != nil || path != s.path {
		return problem("staging_root_changed")
	}
	current, e := os.Stat(path)
	if e != nil || !os.SameFile(s.info, current) {
		return problem("staging_root_changed")
	}
	markerFile, e := s.dir.Open(markerName, 4096)
	if e != nil {
		return problem("staging_root_changed")
	}
	raw, readErr := io.ReadAll(markerFile)
	markerInfo, statErr := markerFile.Stat()
	markerFile.Close()
	var marker rootMarker
	if readErr != nil || statErr != nil || markerInfo.Mode().Perm() != 0600 || decode(raw, &marker) != nil || marker != s.marker {
		return problem("staging_root_changed")
	}
	return nil
}
func syncRoot(root *os.Root) error {
	directory, e := root.Open(".")
	if e != nil {
		return problem("staging_sync_unconfirmed")
	}
	defer directory.Close()
	if e = directory.Sync(); e != nil {
		return problem("staging_sync_unconfirmed")
	}
	return nil
}
func decode(raw []byte, target any) error {
	if len(raw) > recordLimit {
		return problem("staging_record_invalid")
	}
	if e := uniqueJSON(raw); e != nil {
		return e
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil || d.Decode(new(any)) != io.EOF {
		return problem("staging_record_invalid")
	}
	return nil
}
func digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func authorize(ctx context.Context, fn func(context.Context) error) error {
	if fn == nil || fn(ctx) != nil || ctx.Err() != nil {
		return problem("result_authorization_unavailable")
	}
	return nil
}
func saveContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

type downloadFacts struct {
	Transport        string `json:"transport,omitempty"`
	URL              string `json:"result_url"`
	HTTPStatus       int    `json:"http_status,omitempty"`
	Redirects        int    `json:"redirects"`
	ReadBytes        int64  `json:"read_bytes"`
	WrittenBytes     int64  `json:"written_bytes"`
	ReadSHA256       string `json:"read_sha256"`
	WrittenSHA256    string `json:"written_sha256"`
	StreamComplete   bool   `json:"stream_complete"`
	MediaValid       bool   `json:"media_valid"`
	Authorized       bool   `json:"authorized_at_return"`
	TransferVerified bool   `json:"transfer_verified"`
	Kind             string `json:"kind,omitempty"`
	MIME             string `json:"mime,omitempty"`
	Extension        string `json:"extension,omitempty"`
}

func downloadPrivate(ctx context.Context, url string, writer io.Writer, authorize func(context.Context) error) (downloadFacts, error) {
	receipt, e := videoprovider.DownloadResult(ctx, url, writer, videoprovider.DownloadOptions{MaxBytes: resources.MaxBytes, ExpectedKind: "video", Authorize: authorize, Transport: videoprovider.NewResultTransport()})
	raw, jsonErr := receipt.PrivateJSON()
	var facts downloadFacts
	if jsonErr != nil || decode(raw, &facts) != nil {
		return facts, problem("download_receipt_invalid")
	}
	return facts, e
}

func downloadAllMedia(ctx context.Context, url string, writer io.Writer, authorize func(context.Context) error) (downloadFacts, error) {
	receipt, e := videoprovider.DownloadResult(ctx, url, writer, videoprovider.DownloadOptions{MaxBytes: resources.MaxBytes, Authorize: authorize, Transport: videoprovider.NewResultTransport()})
	raw, jsonErr := receipt.PrivateJSON()
	var facts downloadFacts
	if jsonErr != nil || decode(raw, &facts) != nil {
		return facts, problem("download_receipt_invalid")
	}
	facts.Transport = "media_any"
	return facts, e
}

type record struct {
	LocalOriginal  *localBinding      `json:"local_original,omitempty"`
	NamePolicy     string             `json:"name_policy,omitempty"`
	DownloadPolicy string             `json:"download_policy,omitempty"`
	Version        int                `json:"version"`
	RootID         string             `json:"root_id"`
	TaskID         string             `json:"task_id"`
	ApplicationID  string             `json:"application_id"`
	ResourceID     string             `json:"resource_id"`
	URLSHA256      string             `json:"source_url_sha256"`
	Token          string             `json:"local_token"`
	Phase          string             `json:"phase"`
	Download       *downloadFacts     `json:"download,omitempty"`
	Resource       *protocol.Resource `json:"resource,omitempty"`
}

func (s *Stager) load(taskID, applicationID string) (record, []byte, error) {
	var r record
	f, e := s.dir.Open(taskID+".json", recordLimit)
	if e != nil {
		return r, nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || info.Mode().Perm() != 0600 {
		return r, nil, problem("staging_record_invalid")
	}
	raw, e := io.ReadAll(f)
	if e != nil || decode(raw, &r) != nil {
		return r, nil, problem("staging_record_invalid")
	}
	if !validLocalRecord(r) || (r.NamePolicy != "" && r.NamePolicy != "source_mime_subtype_v1" && r.NamePolicy != localNamePolicy) || (r.DownloadPolicy != "" && r.DownloadPolicy != "media_any" && r.DownloadPolicy != localPolicy) || r.Version != 1 || r.RootID != s.marker.ID || r.TaskID != taskID || r.ApplicationID != applicationID || r.ResourceID != ResourceID(taskID) || (r.Token != taskID+".media" && !inlineToken(taskID, r.Token)) || !shaValid(r.URLSHA256) || !contains(r.Phase, "downloading", "partial", "complete", "publication_started", "published") || r.Resource != nil && r.Phase != "published" {
		return r, nil, problem("staging_binding_conflict")
	}
	return r, raw, nil
}
func contains(value string, values ...string) bool {
	for _, v := range values {
		if value == v {
			return true
		}
	}
	return false
}
func (s *Stager) save(ctx context.Context, r record, prior []byte) ([]byte, error) {
	if e := s.checkRoot(); e != nil {
		return nil, e
	}
	raw, e := json.Marshal(r)
	if e != nil {
		return nil, problem("staging_record_invalid")
	}
	_, e = s.dir.Replace(ctx, r.TaskID+".json", bytes.NewReader(raw), recordLimit, func(f *os.File) error {
		if f == nil {
			if prior != nil {
				return problem("staging_record_changed")
			}
			return nil
		}
		if prior == nil {
			return problem("staging_record_exists")
		}
		existing, e := io.ReadAll(f)
		if e != nil || !bytes.Equal(existing, prior) {
			return problem("staging_record_changed")
		}
		return nil
	})
	if e != nil {
		return nil, problem("staging_record_unconfirmed")
	}
	return raw, nil
}
func observeRecord(r record, observe func(taskstore.ModelObservation) error) error {
	if observe == nil {
		return problem("result_observer_missing")
	}
	raw, e := json.Marshal(struct {
		VideoResult record `json:"video_result"`
	}{r})
	if e != nil || len(raw) > recordLimit {
		return problem("staging_record_invalid")
	}
	if e = observe(taskstore.ModelObservation{Private: raw}); e != nil {
		return problem("result_observation_unconfirmed")
	}
	return nil
}
