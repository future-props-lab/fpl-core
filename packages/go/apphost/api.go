// Package apphost exposes the language-organized entry point for FPL applications.
package apphost

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/protocol"
	provider "github.com/future-props-lab/fpl-core/apphost"
)

type (
	Authority                  = provider.Authority
	BackgroundJobAuthorization = provider.BackgroundJobAuthorization
	BackgroundJobs             = provider.BackgroundJobs
	Config                     = provider.Config
	Definition                 = provider.Definition
	EditorBarrier              = provider.EditorBarrier
	EditorSummary              = provider.EditorSummary
	Host                       = provider.Host
	IdentityConfig             = provider.IdentityConfig
	JobAuthorization           = provider.JobAuthorization
	LedgerCheck                = provider.LedgerCheck
	OperationDescriptor        = provider.OperationDescriptor
	OperationParameter         = provider.OperationParameter
	PeerAuthority              = provider.PeerAuthority
	PeerRoutes                 = provider.PeerRoutes
	PluginAccess               = provider.PluginAccess
	Principal                  = provider.Principal
	ProjectFileBrowser         = provider.ProjectFileBrowser
	ReadOperation              = provider.ReadOperation
	Runtime                    = provider.Runtime
	WriteOperation             = provider.WriteOperation
)

func LifecycleBlockers(ctx context.Context, checks []LedgerCheck) ([]protocol.LifecycleBlocker, error) {
	return provider.LifecycleBlockers(ctx, checks)
}

func WebHandler(root string) (http.Handler, error) {
	return provider.WebHandler(root)
}

func Run(ctx context.Context, args []string, d Definition) error {
	return provider.Run(ctx, args, d)
}

func Current(ctx context.Context) (Principal, error) {
	return provider.Current(ctx)
}

func New(cfg Config) (*Host, error) {
	return provider.New(cfg)
}

func NewPluginAccess(root, application, origin string) (*PluginAccess, error) {
	return provider.NewPluginAccess(root, application, origin)
}

func NewPeerRoutes(root string) *PeerRoutes {
	return provider.NewPeerRoutes(root)
}

func PeerGrant(ctx context.Context) (protocol.PeerGrant, bool) {
	return provider.PeerGrant(ctx)
}

func InstallAssistantOperations(mux *http.ServeMux, operations []ReadOperation, peers ...*PeerRoutes) error {
	return provider.InstallAssistantOperations(mux, operations, peers...)
}

func InstallAssistantCapabilities(mux *http.ServeMux, operations []ReadOperation, writes []WriteOperation, peers ...*PeerRoutes) error {
	return provider.InstallAssistantCapabilities(mux, operations, writes, peers...)
}

func RestoreBackgroundJobAuthorization(raw json.RawMessage) (BackgroundJobAuthorization, error) {
	return provider.RestoreBackgroundJobAuthorization(raw)
}

func CheckBusinessUpgrade(root string) error {
	return provider.CheckBusinessUpgrade(root)
}

func UpgradeBusiness(ctx context.Context, root, application string, registries map[string][]sqlite.Migration) error {
	return provider.UpgradeBusiness(ctx, root, application, registries)
}
