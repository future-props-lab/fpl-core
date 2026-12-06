// Package originals provides Core's stopped maintenance port for provider-owned
// projections of preserved originals. It copies no files and grants no runtime
// activation. Evidence is short lived and cannot be serialized as authority.
package originals

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/migrationassets"
)

type Source = migrationassets.Source
type Config = migrationassets.Config
type Store = migrationassets.Store
type Evidence = migrationassets.Evidence
type Provenance = migrationassets.Provenance
type Projection = migrationassets.Projection
type Inventory = migrationassets.Inventory
type MetadataRequest = migrationassets.MetadataRequest

var ErrUnverified = migrationassets.ErrUnverified

func Open(ctx context.Context, c Config) (*Store, error) { return migrationassets.Open(ctx, c) }

type OrganizationEvidence = migrationassets.OrganizationEvidence
type OrganizationSnapshot = migrationassets.OrganizationSnapshot
type FolderSnapshot = migrationassets.FolderSnapshot
type VisualLinkSnapshot = migrationassets.VisualLinkSnapshot
type ReferenceSetSnapshot = migrationassets.ReferenceSetSnapshot
type ReferencePinSnapshot = migrationassets.ReferencePinSnapshot
