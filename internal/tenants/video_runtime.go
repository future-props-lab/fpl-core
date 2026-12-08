package tenants

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/imageexecution"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoexecution"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
)

// Initialization/upgrade are explicit profile maintenance. Open never creates
// an empty substitute for a missing staging root or a sole unknown original.
func upgradeVideoResults(ctx context.Context, root string, store *taskstore.Store) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	library, err := resources.Open(filepath.Join(root, "state"), store)
	if err != nil {
		return err
	}
	path := filepath.Join(root, "video-results")
	var staged *videoresult.Stager
	if _, err = os.Lstat(path); os.IsNotExist(err) {
		staged, err = videoresult.Initialize(path, library)
	} else if err == nil {
		staged, err = videoresult.Open(path, library)
	}
	if err != nil {
		return err
	}
	return errors.Join(ctx.Err(), staged.Close())
}

func requireVideoResultsEmpty(ctx context.Context, root string, store *taskstore.Store) error {
	library, err := resources.Open(filepath.Join(root, "state"), store)
	if err != nil {
		return err
	}
	staged, err := videoresult.Open(filepath.Join(root, "video-results"), library)
	if err != nil {
		return err
	}
	defer staged.Close()
	return staged.RequireEmpty(ctx)
}

func newVideoDriver(t *Tenant) (execution.Driver, error) {
	// Configured supplier endpoints retain the catalog's HTTPS / local HTTP
	// policy. Generated result URLs use their stricter pinned-public transport.
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 15 * time.Second}).DialContext, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 120 * time.Second, MaxResponseHeaderBytes: 64 << 10}
	standard := execution.NewHTTPDriver(t.Catalog, t.Resources)
	standard.Results = t.VideoResults
	images := &imageexecution.Driver{Fallback: standard, Catalog: t.Catalog, Results: t.VideoResults, Transport: transport}
	history := &videoexecution.Driver{Fallback: images, Catalog: t.Catalog, Results: t.VideoResults, Transport: transport}
	return &execution.StandardGate{Active: standard, Historical: history}, nil
}
