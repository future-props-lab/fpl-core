package taskstore

import (
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"time"
)

func integrationTimestamp(value time.Time) string { return integrationstorage.Timestamp(value) }
