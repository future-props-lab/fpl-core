package assistant

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type ImageInspector interface {
	InspectGeneratedImage(context.Context, io.Reader, int64) (protocol.AssistantImageMetadata, error)
}

func imageKey(item string) string {
	sum := sha256.Sum256([]byte(item))
	return "codex-image:" + hex.EncodeToString(sum[:])
}
func validateImageItem(item string) error {
	raw, err := json.Marshal(map[string]string{"item_id": item, "status": "started"})
	if err != nil {
		return err
	}
	if _, err = contracts().Normalize("ImageGenerationEvent", raw); err != nil {
		return invalidInput()
	}
	return nil
}

func (o OwnedRun) requireImageRun(ctx context.Context, q query) error {
	if err := o.requireRunning(ctx, q); err != nil {
		return err
	}
	var agent, mode, config string
	if err := q.QueryRowContext(ctx, `SELECT agent_id,mode,execution_config FROM amadeus_runs WHERE id=?`, o.id).Scan(&agent, &mode, &config); err != nil {
		return err
	}
	var settings struct {
		Enabled *bool `json:"codex_image_generation"`
	}
	if err := json.Unmarshal([]byte(config), &settings); err != nil {
		return err
	}
	if agent != "codex" || mode != "agent" || settings.Enabled != nil && !*settings.Enabled {
		return fault.New(403, "image_generation_disabled", "当前运行未启用 Codex 生图")
	}
	return nil
}

func (o OwnedRun) imageReceipt(ctx context.Context, q query, item string) (json.RawMessage, error) {
	if _, _, err := o.owned(ctx, q); err != nil {
		return nil, err
	}
	var kind, payload string
	err := q.QueryRowContext(ctx, `SELECT kind,payload_json FROM amadeus_run_events WHERE run_id=? AND owner_user_id=? AND idempotency_key=?`, o.id, o.records.owner, imageKey(item)).Scan(&kind, &payload)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var event struct {
		Item   string          `json:"item_id"`
		Status string          `json:"status"`
		Image  json.RawMessage `json:"image"`
	}
	if json.Unmarshal([]byte(payload), &event) != nil || kind != "image_generation" || event.Item != item || event.Status != "completed" {
		return nil, fault.New(409, "image_receipt_conflict", "生成图片原回执不一致")
	}
	value, err := contracts().Normalize("GeneratedImage", event.Image)
	if err != nil {
		return nil, fault.New(409, "image_receipt_conflict", "生成图片原回执无效")
	}
	return value, nil
}

// GeneratedImageReceipt reads a committed event through a separate connection,
// including after a lost acknowledgement or terminal run. It does not generate,
// upload, rewrite or infer a replacement for a missing original.
func (o OwnedRun) GeneratedImageReceipt(ctx context.Context, item string) (json.RawMessage, error) {
	if err := validateImageItem(item); err != nil {
		return nil, err
	}
	if err := o.records.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(o.records.store.root, "amadeus.sqlite3"), false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return o.imageReceipt(ctx, db, item)
}

type imageInputReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r imageInputReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(data)
}

// SaveGeneratedImage keeps a decoded immutable original before atomically
// recording its event/config. If SQL or authorization fails after publication,
// the original is deliberately retained; a caller queries the original receipt.
func (o OwnedRun) SaveGeneratedImage(ctx context.Context, item string, input io.Reader, size int64, inspect ImageInspector) (json.RawMessage, error) {
	if err := validateImageItem(item); err != nil {
		return nil, err
	}
	if input == nil || size <= 0 || size > MaxWorkFileBytes {
		return nil, fault.New(422, "invalid_generated_image", "生成图片为空或超过 50 MiB")
	}
	if inspect == nil {
		return nil, fault.New(503, "image_engine_unavailable", "图片解码端口未连接")
	}
	r := o.records
	if err := r.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	if err := o.requireImageRun(ctx, r.store.db); err != nil {
		return nil, err
	}
	temporary, err := os.CreateTemp("", "fpl-assistant-original-*")
	if err != nil {
		return nil, err
	}
	defer temporary.Close()
	if err = os.Remove(temporary.Name()); err != nil {
		return nil, err
	}
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(temporary, digest), io.LimitReader(imageInputReader{ctx, input}, MaxWorkFileBytes+1))
	if err != nil {
		return nil, err
	}
	if n != size || n > MaxWorkFileBytes {
		return nil, fault.New(422, "invalid_generated_image", "生成图片字节数不符或超过限制")
	}
	if _, err = temporary.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	meta, err := inspect.InspectGeneratedImage(ctx, temporary, n)
	if err != nil {
		return nil, err
	}
	suffix := map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp"}[meta.MIME]
	checksum := hex.EncodeToString(digest.Sum(nil))
	if suffix == "" || meta.Bytes != n || meta.SHA256 != checksum || meta.Width <= 0 || meta.Height <= 0 || meta.Height > 40_000_000 || meta.Width > 40_000_000/meta.Height {
		return nil, fault.New(422, "invalid_generated_image", "原件与解码回执不一致")
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	unlock := r.store.lockWorkspace(o.conversation)
	defer unlock()
	if err = o.requireImageRun(ctx, r.store.db); err != nil {
		return nil, err
	}
	identity := sha256.Sum256([]byte(item))
	name := "codex-" + o.id + "-" + hex.EncodeToString(identity[:])[:20] + "." + suffix
	image := protocol.AssistantGeneratedImage{Kind: "outputs", Name: name, Bytes: n, SHA256: checksum, MIME: meta.MIME, Width: meta.Width, Height: meta.Height}
	value, err := json.Marshal(image)
	if err != nil {
		return nil, err
	}
	value, err = contracts().Normalize("GeneratedImage", value)
	if err != nil {
		return nil, err
	}
	if prior, err := o.imageReceipt(ctx, r.store.db, item); err != nil {
		return nil, err
	} else if prior != nil && string(prior) != string(value) {
		return nil, fault.New(409, "image_receipt_conflict", "同一图片标识已用于不同原件")
	}
	relative, err := workFilePath(o.conversation, "outputs", name)
	if err != nil {
		return nil, err
	}
	dir, err := privatefile.OpenDirectory(r.store.root, relative, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if _, err = temporary.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	same := errors.New("same immutable original")
	_, err = dir.Replace(ctx, name, temporary, MaxWorkFileBytes, func(prior *os.File) error {
		if err := o.requireImageRun(ctx, r.store.db); err != nil {
			return err
		}
		if err := r.authorizeMutation(ctx); err != nil {
			return err
		}
		if prior == nil {
			return nil
		}
		fact, err := fileFact("outputs", name, prior)
		if err != nil {
			return err
		}
		if fact.Bytes != n || fact.SHA256 != checksum {
			return fault.New(409, "image_receipt_conflict", "生成图片回执与原件不一致")
		}
		return same
	})
	if err != nil && !errors.Is(err, same) {
		return nil, err
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	event, err := json.Marshal(map[string]any{"kind": "image_generation", "payload": map[string]any{"item_id": item, "status": "completed", "image": image}, "idempotency_key": imageKey(item)})
	if err != nil {
		return nil, err
	}
	if _, err = o.appendEvent(ctx, event, &image); err != nil {
		var uncertain *sqlite.CommitError
		if errors.As(err, &uncertain) {
			readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			if receipt, readErr := o.GeneratedImageReceipt(readCtx, item); readErr == nil && receipt != nil {
				return receipt, nil
			}
		}
		return nil, err
	}
	return value, nil
}
