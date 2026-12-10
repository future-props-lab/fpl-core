package embedded

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const publicHistoryName = "published-public-history.json"

type publicHistory struct {
	Version                                                                            int
	State, Application, Account, Instance, SourceRootSHA256, CoreHandoverSHA256, Proof string
	Assistant                                                                          assistant.HistoryReceipt
	Agents                                                                             codeagents.HistoryReceipt
	Archive                                                                            sourcebusiness.TreeArchiveReceipt
}

func publicHistoryBody(p publicHistory) []byte { p.Proof = ""; return mustJSON(p) }
func publicHistoryCipher(c apphost.EmbeddedConfig, account string) (*secrets.Cipher, error) {
	return secrets.Load(filepath.Join(targetProfile(c, account), "access"))
}
func verifyPublicHistory(ctx context.Context, c apphost.EmbeddedConfig, w workspace, h sourceHandover) (*publicHistory, error) {
	raw, e := privatefile.Read(filepath.Join(c.Root, publicHistoryName), 128<<10)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var p publicHistory
	if json.Unmarshal(raw, &p) != nil || !bytes.Equal(raw, mustJSON(p)) || p.Version != 1 || p.State != "published_observation_only" || p.Application != c.ApplicationID || p.Account != h.Account || p.Instance != w.Instance || p.CoreHandoverSHA256 != w.SourceHandoverSHA256 || p.Archive.ManifestSHA256 != h.Original.ManifestSHA256 || len(p.SourceRootSHA256) != 64 {
		return nil, sourceConflict()
	}
	cipher, e := publicHistoryCipher(c, p.Account)
	if e != nil {
		return nil, e
	}
	plain, e := cipher.Decrypt(p.Proof)
	if e != nil || plain != "FPL-PUBLIC-HISTORY-v1:"+handoverHash(publicHistoryBody(p)) {
		return nil, sourceConflict()
	}
	binding := handoverHash([]byte(w.SourceHandoverSHA256 + ":" + p.SourceRootSHA256 + ":" + p.Archive.PlanSHA256))
	if p.Assistant.BindingSHA256 != binding {
		return nil, sourceConflict()
	}
	if e = assistant.VerifyHistory(ctx, filepath.Join(targetProfile(c, p.Account), "amadeus"), binding, p.Assistant.PlanSHA256); e != nil {
		return nil, e
	}
	if e = codeagents.VerifyHistory(ctx, filepath.Join(c.Root, "source-agent-history"), p.Agents); e != nil {
		return nil, e
	}
	return &p, nil
}
func (Provider) MigrateHistory(ctx context.Context, c apphost.EmbeddedConfig, sourceCore string) (apphost.EmbeddedHistoryReceipt, error) {
	var out apphost.EmbeddedHistoryReceipt
	if e := validate(c); e != nil {
		return out, e
	}
	if !filepath.IsAbs(sourceCore) || filepath.Clean(sourceCore) != sourceCore || sourceCore == c.Root {
		return out, sourceConflict()
	}
	if _, e := privatefile.CheckRoot(sourceCore); e != nil {
		return out, e
	}
	w, e := read(c)
	if e != nil || w.SourceHandoverSHA256 == "" {
		return out, sourceConflict()
	}
	h, e := verifyHandover(ctx, c, w)
	if e != nil {
		return out, e
	}
	prior, e := verifyPublicHistory(ctx, c, w, *h)
	if e != nil {
		return out, e
	}
	rootSHA := handoverHash([]byte(sourceCore))
	if prior != nil {
		if prior.SourceRootSHA256 != rootSHA {
			return out, sourceConflict()
		}
		return publicHistoryReport(*prior), nil
	}
	source, e := captureHistorySource(ctx, sourceCore, *h)
	if e != nil {
		return out, e
	}
	defer source.Close()
	if e = source.Check(ctx); e != nil {
		return out, e
	}
	ownerRaw, e := privatefile.Read(filepath.Join(sourceCore, "owner.json"), 4096)
	if e != nil {
		return out, e
	}
	var owner struct{ Instance string }
	if json.Unmarshal(ownerRaw, &owner) != nil || owner.Instance != h.Original.CoreInstance {
		return out, sourceConflict()
	}
	originRaw, e := privatefile.Read(filepath.Join(sourceCore, "source-history/origin.json"), 16<<10)
	if e != nil {
		return out, e
	}
	var origin struct {
		Version                                                         int
		RootOwnerSHA256, IdentitySHA256, ManifestSHA256, SourceRevision string
	}
	if json.Unmarshal(originRaw, &origin) != nil || origin.Version != 1 || origin.RootOwnerSHA256 != handoverHash(ownerRaw) || origin.IdentitySHA256 != h.Original.IdentitySHA256 || origin.ManifestSHA256 != h.Original.ManifestSHA256 {
		return out, sourceConflict()
	}
	receiptRaw, e := privatefile.Read(filepath.Join(sourceCore, "source-history/receipt.json"), 128<<10)
	if e != nil {
		return out, e
	}
	var archives struct {
		OK       bool                                         `json:"ok"`
		State    string                                       `json:"state"`
		Archives map[string]sourcebusiness.TreeArchiveReceipt `json:"archives"`
	}
	if json.Unmarshal(receiptRaw, &archives) != nil || !archives.OK || archives.State != "history_preserved_only" {
		return out, sourceConflict()
	}
	archive, ok := archives.Archives["amadeus"]
	if !ok || archive.ManifestSHA256 != h.Original.ManifestSHA256 || archive.SourceRevision != origin.SourceRevision {
		return out, sourceConflict()
	}
	scratch, e := os.MkdirTemp(c.Root, ".public-history-read-*")
	if e != nil {
		return out, e
	}
	defer os.RemoveAll(scratch)
	frozen, e := assistant.ReadArchivedHistory(ctx, assistant.HistoryArchiveConfig{Root: filepath.Join(sourceCore, "source-history/amadeus"), Receipt: archive, SourceOwner: h.Account, Account: h.Account, TempDir: scratch})
	if e != nil {
		return out, e
	}
	native, e := assistant.ReadNativeHistory(ctx, filepath.Join(sourceCore, "accounts", handoverHash([]byte(h.Account)), "amadeus"), h.Account)
	if e != nil {
		return out, e
	}
	agents, e := codeagents.ReadHistory(ctx, sourceCore, owner.Instance)
	if e != nil {
		return out, e
	}
	p := publicHistory{Version: 1, State: "published_observation_only", Application: c.ApplicationID, Account: h.Account, Instance: w.Instance, SourceRootSHA256: rootSHA, CoreHandoverSHA256: w.SourceHandoverSHA256, Archive: archive}
	binding := handoverHash([]byte(w.SourceHandoverSHA256 + ":" + rootSHA + ":" + archive.PlanSHA256))
	store, e := assistant.OpenForHistoryImport(ctx, filepath.Join(targetProfile(c, h.Account), "amadeus"))
	if e != nil {
		return out, e
	}
	p.Assistant, e = store.ImportHistory(ctx, []*assistant.HistorySnapshot{frozen, native}, binding, h.Account)
	closeErr := store.Close()
	if e != nil {
		return out, e
	}
	if closeErr != nil {
		return out, closeErr
	}
	dir, e := privatefile.OpenDirectory(c.Root, "source-agent-history", true)
	if e != nil {
		return out, e
	}
	dir.Close()
	p.Agents, e = agents.Preserve(ctx, filepath.Join(c.Root, "source-agent-history"))
	if e != nil {
		return out, e
	}
	for _, check := range []func(context.Context) error{source.Check, frozen.Check, native.Check, agents.Check} {
		if e = check(ctx); e != nil {
			return out, e
		}
	}
	cipher, e := publicHistoryCipher(c, h.Account)
	if e != nil {
		return out, e
	}
	p.Proof, e = cipher.Encrypt("FPL-PUBLIC-HISTORY-v1:" + handoverHash(publicHistoryBody(p)))
	if e != nil {
		return out, e
	}
	if e = privatefile.Write(filepath.Join(c.Root, publicHistoryName), mustJSON(p)); e != nil {
		return out, e
	}
	if _, e = verifyPublicHistory(ctx, c, w, *h); e != nil {
		return out, e
	}
	return publicHistoryReport(p), nil
}
func publicHistoryReport(p publicHistory) apphost.EmbeddedHistoryReceipt {
	return apphost.EmbeddedHistoryReceipt{State: p.State, AccountSHA256: handoverHash([]byte(p.Account)), ReceiptSHA256: handoverHash(mustJSON(p)), Conversations: p.Assistant.Rows["amadeus_conversations"], Runs: p.Assistant.Rows["amadeus_runs"], Files: p.Assistant.Files, UnknownJobs: p.Assistant.UnknownJobs}
}
func publicHistoryFresh(c apphost.EmbeddedConfig, p publicHistory) func(context.Context) error {
	expected := handoverHash(mustJSON(p))
	return func(ctx context.Context) error {
		raw, e := privatefile.Read(filepath.Join(c.Root, publicHistoryName), 128<<10)
		if e != nil || handoverHash(raw) != expected {
			return fmt.Errorf("公共历史发布证明已变化")
		}
		return ctx.Err()
	}
}
func publicHistoryMethod(method string) bool {
	return strings.HasPrefix(method, "assistant.") || strings.HasPrefix(method, "code-agents.")
}

func publicHistoryBoundary(next http.Handler, fresh func(context.Context) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/amadeus") || strings.HasPrefix(r.URL.Path, "/v1/assistant") || strings.HasPrefix(r.URL.Path, "/v1/code-agents") {
			if e := fresh(r.Context()); e != nil {
				fault.Write(w, fault.New(409, "history_publication_invalid", "公共历史发布证明未确认，原记录保持保留"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
