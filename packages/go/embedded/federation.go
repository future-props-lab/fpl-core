package embedded

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
)

// watchOffline never needs a remote credential. Restore online access with
// a fresh sign-in once the original issuer actually responds again.
func watchOffline(store *identity.Store, issuer string) func() error {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if !store.HasOfflineSessions(ctx) {
				continue
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
			if err != nil {
				continue
			}
			resp, err := client.Do(req)
			if err != nil {
				continue
			}
			var result struct {
				Issuer string `json:"issuer"`
			}
			err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result)
			resp.Body.Close()
			if err == nil && resp.StatusCode == 200 && result.Issuer == issuer {
				_ = store.EndOfflineSessions(ctx)
			}
		}
	}()
	return func() error { cancel(); <-done; return nil }
}
