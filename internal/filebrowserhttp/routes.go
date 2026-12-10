package filebrowserhttp

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
	"strconv"
)

type WriteRoute struct{ Pattern, Entity, Action string }

func WriteRoutes(prefix string) []WriteRoute {
	return []WriteRoute{
		{"POST " + prefix + "/folders", "folders", "create"},
		{"PATCH " + prefix + "/folders/{id}", "folders", "patch"},
		{"DELETE " + prefix + "/folders/{id}", "folders", "remove"},
		{"PATCH " + prefix + "/entries/{id}", "entries", "patch"},
		{"DELETE " + prefix + "/entries/{id}", "entries", "remove"},
	}
}
func DecodeMutation(w http.ResponseWriter, r *http.Request, route WriteRoute) (protocol.LibraryMutation, error) {
	out := protocol.LibraryMutation{Entity: route.Entity, Action: route.Action, ID: r.PathValue("id")}
	if r.Method == "DELETE" {
		revision, err := strconv.ParseInt(r.URL.Query().Get("expected_revision"), 10, 64)
		if err != nil || revision < 1 {
			return out, fault.New(422, "validation", "需要文件修订版本")
		}
		out.Input, _ = json.Marshal(map[string]int64{"expected_revision": revision})
		return out, nil
	}
	raw, err := jsonio.Decode[json.RawMessage](w, r, 4096)
	out.Input = raw
	return out, err
}
