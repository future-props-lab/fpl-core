package apphost

import (
	"fmt"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func assistantOperationPeer(r *http.Request) (Principal, protocol.PeerGrant, error) {
	p, err := Current(r.Context())
	if err != nil {
		return p, protocol.PeerGrant{}, err
	}
	g, ok := PeerGrant(r.Context())
	if !ok || g.Source != "core" || g.Purpose != protocol.AssistantOperationsPurpose {
		return p, g, fault.New(403, "peer_scope_mismatch", "助手读取需要专用授权")
	}
	return p, g, nil
}

func installAssistantOperationPeers(mux *http.ServeMux, operations map[string]ReadOperation, catalog []OperationDescriptor, peers []*PeerRoutes) error {
	if len(peers) == 0 {
		return nil
	}
	if len(peers) != 1 || peers[0] == nil {
		return fmt.Errorf("助手读取需要唯一提供方交接端口")
	}
	peers[0].Handle("GET", protocol.AssistantOperationsPath, protocol.AssistantOperationsPurpose, []string{"core"}, 0, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, g, err := assistantOperationPeer(r)
		if err != nil {
			return err
		}
		items := []OperationDescriptor{}
		for _, op := range catalog {
			if op.Resource == g.TargetService {
				items = append(items, op)
			}
		}
		if len(items) == 0 {
			return fault.New(503, "operation_catalog_unavailable", "提供方未声明目标资源的实际读取操作")
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	peers[0].Handle("POST", protocol.AssistantOperationReadPath, protocol.AssistantOperationsPurpose, []string{"core"}, 1<<20, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, g, err := assistantOperationPeer(r)
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[protocol.AssistantOperationCall](w, r, 1<<20)
		if err != nil {
			return err
		}
		op, ok := operations[input.Operation]
		if !ok || op.Resource != g.TargetService {
			return fault.New(422, "unsupported_tool", "本提供方未声明此读取操作")
		}
		result, err := readRegisteredOperation(mux, r, p, op, input.Arguments)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	return nil
}
