package custody

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/google/uuid"
)

type ProjectionMode string

const (
	CurrentProjection    ProjectionMode = "current"
	HistoricalProjection ProjectionMode = "historical"
)

// ProjectionRequest describes a baseline fact asserted by the provider's own
// committed import receipt. Owner/application are fixed at construction, never
// accepted from an HTTP payload. A request by itself authorizes nothing.
type ProjectionRequest struct {
	AssetID               string         `json:"asset_id"`
	ResourceKind          string         `json:"resource_kind"`
	ResourceID            string         `json:"resource_id"`
	ResourceRevision      int64          `json:"resource_revision"`
	ProviderReceiptSHA256 string         `json:"provider_receipt_sha256"`
	PlanSHA256            string         `json:"plan_sha256"`
	Source                SourceEvidence `json:"source"`
	Mode                  ProjectionMode `json:"mode"`
}
type Projection struct {
	Owner       string `json:"owner"`
	Application string `json:"application"`
	ProjectionRequest
}

func (p Projection) Format(f fmt.State, _ rune) {
	io.WriteString(f, "custody.Projection(private baseline fact)")
}

// ProviderReceiptState is returned only by a trusted internal verifier which
// checked the actual provider-owned receipt against every Projection field.
// CurrentEligible is an explicit provider conclusion, never inferred from old
// placement, a missing pin, a request flag or the alias's disposition.
type ProviderReceiptState struct {
	State           string
	CurrentEligible bool
}
type ProviderReceiptVerifier func(context.Context, Projection) (ProviderReceiptState, error)

// ReadScope has no caller-selected owner/application. It is an exact business
// reference, not a request to read all content belonging to an account.
type ReadScope struct {
	Owner, Application, AssetID, ResourceKind, ResourceID string
	ResourceRevision                                      int64
	Mode                                                  ProjectionMode
}
type ReadRequest struct {
	AssetID, ResourceKind, ResourceID string
	ResourceRevision                  int64
	Mode                              ProjectionMode
}
type ScopeAuthorizer func(context.Context, ReadScope) error

// ActivationChecker consults the single external activation authority. Custody
// does not persist or infer activation from successful copying/projection.
type ActivationChecker func(context.Context, Projection) error
type ReadPolicy struct {
	Historical func(context.Context, Projection) error
}

// OriginalMetadata excludes physical paths, raw cross-application placement and
// raw historical rows. The old UUID remains the application's file identity.
type OriginalMetadata struct {
	AssetID, Filename, MIME, SHA256 string
	ByteSize                        int64
	Projection                      Projection
}

// Syntax matches Core's application IDs; registration and product policy belong
// exclusively to the injected verified-peer/receipt/authorization boundaries.
func validApplication(app string) bool {
	if len(app) < 3 || len(app) > 80 {
		return false
	}
	for _, r := range app {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}
func validResource(kind, id string, revision int64) bool {
	return len(kind) > 0 && len(kind) <= 128 && utf8.ValidString(kind) && !containsControl(kind) && len(id) > 0 && len(id) <= 512 && utf8.ValidString(id) && !containsControl(id) && revision >= 0
}
func containsControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
func validAssetID(id string) bool { u, e := uuid.Parse(id); return e == nil && u.String() == id }
func (r ProjectionRequest) valid() bool {
	if !validAssetID(r.AssetID) || !validResource(r.ResourceKind, r.ResourceID, r.ResourceRevision) || !hashValid(r.ProviderReceiptSHA256, 32) || !hashValid(r.PlanSHA256, 32) || !hashValid(r.Source.Revision, 20) {
		return false
	}
	for _, hash := range []string{r.Source.ManifestSHA256, r.Source.IdentitySHA256, r.Source.AssetsSHA256, r.Source.AssetRowSHA256, r.Source.PlacementSHA256, r.Source.HistorySHA256} {
		if !hashValid(hash, 32) {
			return false
		}
	}
	return r.Mode == CurrentProjection || r.Mode == HistoricalProjection
}
func (p Projection) binding() ([]byte, string, error) {
	if !segment(p.Owner) || !utf8.ValidString(p.Owner) || !validApplication(p.Application) || !p.ProjectionRequest.valid() {
		return nil, "", invalid("提供方迁入引用绑定无效")
	}
	raw, e := json.Marshal(p)
	return raw, digest(raw), e
}
func (p Projection) scope() ReadScope {
	return ReadScope{p.Owner, p.Application, p.AssetID, p.ResourceKind, p.ResourceID, p.ResourceRevision, p.Mode}
}
