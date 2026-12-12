package embedded

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
)

func TestSourcePrivacyForValuesAndPointers(t *testing.T) {
	for _, tc := range []struct {
		value any
		label string
	}{
		{PublishedSource{}, "[private original workspace handover source]"},
		{apphost.PublishedInstallation{}, "[private published source installation]"},
		{tenants.SourceVisualScope{}, "[private verified Visual source scope]"},
		{identity.WorkspaceAccountSnapshot{}, "[private original workspace account]"},
		{taskstore.WorkspaceSnapshot{}, "[private application workspace snapshot]"},
		{integrationstorage.WorkspaceSnapshot{}, "[private native integration workspace]"},
	} {
		for _, v := range []any{tc.value, reflect.New(reflect.TypeOf(tc.value)).Interface()} {
			for _, format := range []string{"%v", "%#v", "%+v", "%s"} {
				if fmt.Sprintf(format, v) != tc.label {
					t.Errorf("%T: private display lost for %s", v, format)
				}
			}
			if data, err := json.Marshal(v); err == nil || len(data) != 0 {
				t.Errorf("%T: private data may be serialized", v)
			}
		}
	}
}

func TestSourcePrivacyWhileInUse(t *testing.T) {
	source := &PublishedSource{config: PublishedSourceConfig{CoreRoot: "private-fixture"}}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 64 {
			source.mu.Lock()
			source.closed = !source.closed
			source.mu.Unlock()
		}
	}()
	defer wg.Wait()
	for range 64 {
		if fmt.Sprintf("%#v", source) != "[private original workspace handover source]" {
			t.Fatal("private display lost while in use")
		}
		if _, err := json.Marshal(source); err == nil {
			t.Fatal("private source can be serialized")
		}
	}
}
