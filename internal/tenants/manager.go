// Package tenants owns explicit account storage provisioning and isolation.
package tenants

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/integrationrun"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type profile struct {
	Schema    int    `json:"schema_version"`
	AccountID string `json:"account_id"`
}
type intent struct {
	Schema          int    `json:"schema_version"`
	AccountID       string `json:"account_id"`
	Status          string `json:"status"`
	MigrationSource string `json:"migration_source_sha256,omitempty"`
}
type Tenant struct {
	AccountID       string
	AssistantBoot   string
	Assistant       *assistant.Store
	Integrations    *integrationstorage.Store
	IntegrationJobs *integrationrun.Manager
	Store           *taskstore.Store
	Resources       *resources.Library
	Cipher          *secrets.Cipher
	Catalog         catalog.Catalog
	Execution       *execution.Broker
	VideoResults    *videoresult.Stager
}
type Manager struct {
	sourceVisual        *SourceVisualScope
	root                string
	boot                string
	mu                  sync.Mutex
	opened              map[string]*Tenant
	closed              bool
	closeDone           chan struct{}
	closeError          error
	stopping            bool
	Authorize           func(context.Context, string, string) error
	AuthorizeCredential func(context.Context, string, string) error
}

func key(id string) string { h := sha256.Sum256([]byte(id)); return hex.EncodeToString(h[:]) }
func New(root string) (*Manager, error) {
	canonical, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{"accounts", "provisioning"} {
		if _, err := privatefile.CheckRoot(filepath.Join(canonical, dir)); err != nil {
			return nil, err
		}
	}
	return &Manager{root: canonical, boot: rand.Text(), opened: map[string]*Tenant{}, closeDone: make(chan struct{})}, nil
}

// InitializeProfile is used only for explicit initialization or migration.
// Opening an established account never manufactures an empty replacement.
func InitializeProfile(ctx context.Context, root, accountID string) error {
	if accountID == "" {
		return fmt.Errorf("账号归属不能为空")
	}
	if _, err := privatefile.CheckRoot(root); err != nil {
		return err
	}
	for _, name := range []string{"access", "state"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			return err
		}
	}
	if _, err := secrets.Initialize(filepath.Join(root, "access")); err != nil {
		return err
	}
	store, err := taskstore.Initialize(ctx, filepath.Join(root, "state"))
	if err != nil {
		return err
	}
	library, err := resources.Initialize(filepath.Join(root, "state"), store)
	if err != nil {
		store.Close()
		return err
	}
	staged, err := videoresult.Initialize(filepath.Join(root, "video-results"), library)
	if err != nil {
		store.Close()
		return err
	}
	if err = staged.Close(); err != nil {
		store.Close()
		return err
	}
	if err := store.Close(); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(root, "amadeus"), 0700); err != nil {
		return err
	}
	chats, err := assistant.Create(ctx, filepath.Join(root, "amadeus"))
	if err != nil {
		return err
	}
	if err = chats.Close(); err != nil {
		return err
	}
	if err = integrationstorage.InitializeAccount(ctx, root); err != nil {
		return err
	}
	return privatefile.JSON(filepath.Join(root, "profile.json"), profile{1, accountID})
}
func (m *Manager) location(a protocol.Account) string {
	if a.Legacy {
		return m.root
	}
	return filepath.Join(m.root, "accounts", key(a.ID))
}
func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// Prepare records publication intent before publishing a newly created profile.
// An identity rollback leaves an owned recovery record, never deletes user files.
func (m *Manager) Prepare(ctx context.Context, a protocol.Account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prepareLocked(ctx, a, "")
}

func (m *Manager) RequireUnused(ctx context.Context, a protocol.Account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || a.ID == "" {
		return fmt.Errorf("账号存储不可用")
	}
	if opened := m.opened[a.ID]; opened != nil {
		if err := opened.Store.RequireEmpty(ctx); err != nil {
			return err
		}
		if err := opened.Assistant.RequireEmpty(ctx); err != nil {
			return err
		}
		if err := opened.Integrations.RequireEmpty(ctx); err != nil {
			return err
		}
		return opened.VideoResults.RequireEmpty(ctx)
	}
	store, err := taskstore.Open(ctx, filepath.Join(m.location(a), "state"))
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.RequireEmpty(ctx); err != nil {
		return err
	}
	chats, err := assistant.Open(ctx, filepath.Join(m.location(a), "amadeus"))
	if err != nil {
		return err
	}
	defer chats.Close()
	if err := chats.RequireEmpty(ctx); err != nil {
		return err
	}
	integrations, err := integrationstorage.Open(ctx, filepath.Join(m.location(a), "integrations"))
	if err != nil {
		return err
	}
	defer integrations.Close()
	if err = integrations.RequireEmpty(ctx); err != nil {
		return err
	}
	return requireVideoResultsEmpty(ctx, m.location(a), store)
}

// PrepareMigration only reuses a private profile prepared for this exact
// frozen source. A normal existing profile is never overwritten or adopted.
func (m *Manager) PrepareMigration(ctx context.Context, a protocol.Account, sourceSHA string) error {
	decoded, err := hex.DecodeString(sourceSHA)
	if err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != sourceSHA {
		return fmt.Errorf("身份迁入来源摘要无效")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.stopping || a.ID == "" || a.Legacy {
		return fmt.Errorf("账号存储不能在此状态创建")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target := m.location(a)
	if _, err := os.Lstat(target); err == nil {
		if _, err := privatefile.CheckRoot(target); err != nil {
			return err
		}
		raw, err := privatefile.Read(filepath.Join(m.root, "provisioning", key(a.ID)+".json"), 4096)
		if err != nil {
			return err
		}
		var prepared intent
		if json.Unmarshal(raw, &prepared) != nil || prepared.Schema != 1 || prepared.AccountID != a.ID || prepared.Status != "prepared" || prepared.MigrationSource != sourceSHA {
			return fmt.Errorf("已有账号存储不属于此迁入，禁止覆盖")
		}
		raw, err = privatefile.Read(filepath.Join(target, "profile.json"), 4096)
		if err != nil {
			return err
		}
		var p profile
		if json.Unmarshal(raw, &p) != nil || p.Schema != 1 || p.AccountID != a.ID {
			return fmt.Errorf("预备账号存储归属不一致")
		}
		return m.beginSourceImportLocked(ctx, sourceSHA)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := m.beginSourceImportLocked(ctx, sourceSHA); err != nil {
		return err
	}
	return m.prepareLocked(ctx, a, sourceSHA)
}
func (m *Manager) prepareLocked(ctx context.Context, a protocol.Account, sourceSHA string) error {
	if m.closed || m.stopping || a.ID == "" || a.Legacy {
		return fmt.Errorf("账号存储不能在此状态创建")
	}
	target := m.location(a)
	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("账号存储已存在，禁止覆盖")
	} else if !os.IsNotExist(err) {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Join(m.root, "accounts"), ".prepare-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := InitializeProfile(ctx, stage, a.ID); err != nil {
		return err
	}
	if err := privatefile.JSON(filepath.Join(m.root, "provisioning", key(a.ID)+".json"), intent{Schema: 1, AccountID: a.ID, Status: "prepared", MigrationSource: sourceSHA}); err != nil {
		return err
	}
	if err := privatefile.PublishDirectory(stage, target); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(target))
}

func (m *Manager) Open(ctx context.Context, a protocol.Account) (*Tenant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || a.ID == "" || !a.Active {
		return nil, fmt.Errorf("账号存储不可用")
	}
	if m.stopping {
		return nil, fault.New(409, "core_stopping", "Core 正在正常退出，暂不接受新业务请求")
	}
	if err := m.checkSourceImportLocked(a); err != nil {
		return nil, err
	}
	if t := m.opened[a.ID]; t != nil {
		return t, nil
	}
	root := m.location(a)
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, fmt.Errorf("账号存储缺失或归属不可用: %w", err)
	}
	data, err := privatefile.Read(filepath.Join(root, "profile.json"), 4096)
	if err != nil {
		return nil, err
	}
	var p profile
	if err := json.Unmarshal(data, &p); err != nil || p.Schema != 1 || p.AccountID != a.ID {
		return nil, fmt.Errorf("账号存储归属不匹配")
	}
	// Check every required store before recovery can mutate other account data.
	// Missing or damaged integration state never becomes an empty replacement.
	integrations, err := integrationstorage.Open(ctx, filepath.Join(root, "integrations"))
	if err != nil {
		return nil, fmt.Errorf("集成存储缺失或版本不匹配，须显式升级或迁入: %w", err)
	}
	keepIntegrations := false
	defer func() {
		if !keepIntegrations {
			integrations.Close()
		}
	}()
	cipher, err := secrets.Load(filepath.Join(root, "access"))
	if err != nil {
		return nil, err
	}
	store, err := taskstore.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		return nil, err
	}
	library, err := resources.Open(filepath.Join(root, "state"), store)
	if err != nil {
		store.Close()
		return nil, err
	}
	staged, err := videoresult.Open(filepath.Join(root, "video-results"), library)
	if err != nil {
		store.Close()
		return nil, err
	}
	keepVideoResults := false
	defer func() {
		if !keepVideoResults {
			staged.Close()
		}
	}()
	if err := (catalog.Catalog{Store: store, Cipher: cipher}).ArchiveStandardRetirement(ctx); err != nil {
		store.Close()
		return nil, err
	}
	if err := store.Recover(ctx); err != nil {
		store.Close()
		return nil, err
	}
	if !a.Legacy && m.sourceVisual == nil {
		if err := privatefile.JSON(filepath.Join(m.root, "provisioning", key(a.ID)+".json"), intent{Schema: 1, AccountID: a.ID, Status: "ready"}); err != nil {
			store.Close()
			return nil, err
		}
	}
	chats, err := assistant.Open(ctx, filepath.Join(root, "amadeus"))
	if err != nil {
		store.Close()
		return nil, err
	}
	if err := chats.RecoverWorkspaceDeletions(ctx); err != nil {
		chats.Close()
		store.Close()
		return nil, err
	}
	if err := chats.RecoverOwnedRuns(ctx, m.boot); err != nil {
		chats.Close()
		store.Close()
		return nil, err
	}
	if err := chats.RecoverOwnedActions(ctx, m.boot); err != nil {
		chats.Close()
		store.Close()
		return nil, err
	}
	t := &Tenant{AccountID: a.ID, AssistantBoot: m.boot, Assistant: chats, Integrations: integrations, Store: store, Resources: library, VideoResults: staged, Cipher: cipher, Catalog: catalog.Catalog{Store: store, Cipher: cipher}}
	t.IntegrationJobs, err = m.newIntegrationJobs(t)
	if err != nil {
		chats.Close()
		store.Close()
		return nil, err
	}
	driver, err := newVideoDriver(t)
	if err != nil {
		t.IntegrationJobs.Close()
		chats.Close()
		store.Close()
		return nil, err
	}
	t.Execution = execution.New(store, t.Catalog, driver)
	if m.Authorize != nil {
		t.Execution.Authorize = func(ctx context.Context, application string) error { return m.Authorize(ctx, a.ID, application) }
	}
	if m.AuthorizeCredential != nil {
		t.Execution.AuthorizeCredential = func(ctx context.Context, id string) error { return m.AuthorizeCredential(ctx, a.ID, id) }
	}
	if err := t.Execution.ResumeNativeQueue(ctx); err != nil {
		err = errors.Join(err, t.IntegrationJobs.Close())
		t.Execution.Close()
		chats.Close()
		store.Close()
		return nil, err
	}
	m.opened[a.ID] = t
	keepIntegrations = true
	keepVideoResults = true
	return t, nil
}
func (m *Manager) Revoke(ctx context.Context, accountID, application string) error {
	m.mu.Lock()
	t := m.opened[accountID]
	m.mu.Unlock()
	if t == nil {
		return nil
	}
	rows, err := t.Store.Tasks(ctx, true)
	if err != nil {
		return err
	}
	var result error
	for _, row := range rows {
		if application != "" && row.Request.ApplicationID != application {
			continue
		}
		switch taskstore.ExecutionOwner(row) {
		case taskstore.IntegrationOwner:
			if t.IntegrationJobs != nil {
				_, err := t.IntegrationJobs.CancelOwnedForRevocation(ctx, row.ID)
				result = errors.Join(result, err)
			}
		case taskstore.UnknownOwner:
			// A protocol-2 marker never grants cancellation power to another
			// controller. Original legacy model cancellation behavior stays separate.
			if row.ExecutionProtocol == 2 {
				continue
			}
			fallthrough
		default:
			_, err := t.Execution.Cancel(ctx, row.ID)
			result = errors.Join(result, err)
		}
	}
	return result
}
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closeDone == nil {
		m.closeDone = make(chan struct{})
	}
	if m.closed {
		done := m.closeDone
		m.mu.Unlock()
		<-done
		m.mu.Lock()
		err := m.closeError
		m.mu.Unlock()
		return err
	}
	m.closed = true
	opened := m.opened
	m.opened = map[string]*Tenant{}
	m.mu.Unlock()
	// Child admission can be waiting for the parent gate. Never join child
	// managers or close their stores while holding that gate.
	var result error
	for _, t := range opened {
		if t.IntegrationJobs != nil {
			result = errors.Join(result, t.IntegrationJobs.Close())
		}
		result = errors.Join(result, t.Execution.Close())
		if t.VideoResults != nil {
			result = errors.Join(result, t.VideoResults.Close())
		}
		result = errors.Join(result, t.Assistant.Close(), t.Integrations.Close(), t.Store.Close())
	}
	m.mu.Lock()
	m.closeError = result
	close(m.closeDone)
	m.mu.Unlock()
	return result
}

func (m *Manager) PendingOutcomes() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, tenant := range m.opened {
		count += tenant.Execution.PendingOutcomes()
	}
	return count
}
