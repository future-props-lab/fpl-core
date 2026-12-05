// Package integrationrun coordinates account-owned integration jobs. Drivers
// know protocols; repositories know storage; this package owns their sequencing.
package integrationrun

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrations/mcpclient"
)

type Repository interface {
	integrations.ExecutionRepository
	integrations.ValidationRepository
	Record(context.Context, string, string) (map[string]any, error)
	MCPTools(context.Context, string) ([]map[string]any, error)
}

type Request struct {
	RequestID        string
	Kind, ResourceID string
	Operation        string // validate or call
	ToolName         string
	ExpectedRevision int64
	Input            json.RawMessage
}

// Authority is supplied by the authenticated server, never from request JSON.
// Authorize must recheck that original browser/account/grant on every call.
type Authority struct {
	CredentialID string
	Authorize    func(context.Context) error
}

func (Authority) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("集成用户授权不能序列化")
}

type Observation struct {
	Dispatched  bool                 `json:"dispatched"`
	Complete    bool                 `json:"complete"`
	OK          bool                 `json:"ok"`
	ErrorCode   string               `json:"error_code,omitempty"`
	StatusCode  *int                 `json:"status_code"`
	ContentType string               `json:"content_type,omitempty"`
	Preview     string               `json:"preview,omitempty"`
	Result      json.RawMessage      `json:"result,omitempty"`
	Discovery   *mcpclient.Discovery `json:"discovery,omitempty"`
}

// Invocation owns already prepared private bytes. It cannot be reconstructed
// from a task ID and must not survive a service restart as execution authority.
type Invocation interface {
	Run(context.Context, func(context.Context) error) (Observation, error)
	RedactInput(json.RawMessage) (json.RawMessage, error)
}

type Preparer interface {
	Prepare(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error)
}
