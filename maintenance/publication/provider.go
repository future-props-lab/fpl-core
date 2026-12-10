// Package publication defines private stopped-provider acknowledgements for
// the explicit source migration coordinator. Documents alone authorize neither
// account activation nor execution; each component owner verifies its stores.
package publication

import (
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/originals"
)

type Provider struct {
	Version                                                                int
	State, Application, Instance, AccountID, CoreOrigin, ApplicationOrigin string
	Source                                                                 originals.Source
	BusinessSHA256, OrganizationPlanSHA256, BaseOriginalPlanSHA256         string
	Projects, GenerationTasks, NodeOutputs, UnavailableHistoricalAssets    int
	Organization                                                           map[string]int
	Sidefiles                                                              sourcebusiness.TreeArchiveReceipt
	Originals                                                              []originals.Projection
}
