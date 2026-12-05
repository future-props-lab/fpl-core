package tenants

import (
	"context"
	"os"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/integrationrun"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (m *Manager) newIntegrationJobs(t *Tenant) (*integrationrun.Manager, error) {
	// Provider deployment policy, not a request or inherited host PATH. macOS
	// Apple Silicon is the first supported platform; absolute paths still work.
	directories := integrationExecutableDirectories()
	resolve, err := integrationrun.NewExecutableResolver(directories...)
	if err != nil {
		return nil, err
	}
	return integrationrun.New(integrationrun.Dependencies{Tasks: t.Store, Repository: t.Integrations, Preparer: integrationrun.Native{Cipher: t.Cipher, ResolveExecutable: resolve, BaseEnvironment: map[string]string{"PATH": strings.Join(directories, string(os.PathListSeparator))}}, Admit: func(ctx context.Context, request taskstore.Request, binding taskstore.IntegrationBinding) (taskstore.Task, *taskstore.OwnedIntegration, error) {
		return m.AdmitIntegration(ctx, t.AccountID, request, binding)
	}}), nil
}

// Keep executable discovery and env-based shebang lookup under one deployment
// policy. Neither source is derived from the desktop host environment.
func integrationExecutableDirectories() []string {
	return []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"}
}

// AdmitIntegration shares the global account/stop fence. Preparation and fresh
// authorization stay outside this gate; this section only persists the local
// task and its private one-use ownership evidence.
func (m *Manager) AdmitIntegration(ctx context.Context, account string, request taskstore.Request, binding taskstore.IntegrationBinding) (taskstore.Task, *taskstore.OwnedIntegration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return taskstore.Task{}, nil, err
	}
	if m.closed || m.stopping {
		return taskstore.Task{}, nil, fault.New(409, "core_stopping", "Core 正在退出，未接收新的集成执行")
	}
	t := m.opened[account]
	if t == nil || t.Store == nil || t.AccountID != account {
		return taskstore.Task{}, nil, fault.New(503, "integration_authorization_unavailable", "集成账号或任务端口未就绪")
	}
	return t.Store.BeginIntegration(ctx, request, binding)
}
