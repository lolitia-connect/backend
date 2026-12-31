package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"unicode/utf8"

	"ariga.io/entcache"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/ent/alyrabinding"
	entnode "github.com/perfect-panel/server/ent/node"
	"github.com/perfect-panel/server/ent/predicate"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/tool"
)

type listenerKey struct{ protocol, id string }

type alyraRoute struct {
	node      *ent.Node
	serviceID string // Empty only for an enabled, unchecked route.
}

type alyraListener struct {
	ingress *types.AlyraIngress
	routes  []alyraRoute
}

// Check bindings before consulting the legacy (merged) roster cache. Read all
// lines for a protected listener, without the legacy node pagination limit.
func alyraNodes(ctx context.Context, db *ent.Client, serverID int64, filters ...predicate.Node) (map[listenerKey][]*ent.Node, error) {
	ctx = entcache.Skip(ctx)
	filters = append(filters, entnode.ServerID(serverID))
	bindings, err := db.AlyraBinding.Query().Where(
		alyrabinding.Or(alyrabinding.VerifySvcID(true), alyrabinding.SvcIDPending(true)),
		alyrabinding.HasNodeWith(filters...),
	).Select(alyrabinding.FieldNodeID, alyrabinding.FieldForwardID, alyrabinding.FieldVerifySvcID, alyrabinding.FieldSvcIDPending, alyrabinding.FieldUpdatedAt).All(ctx)
	if err != nil || len(bindings) == 0 {
		return nil, err
	}
	nodes, err := db.Node.Query().Where(filters...).Order(entnode.ByID()).Select(
		entnode.FieldID, entnode.FieldProtocol, entnode.FieldProtocolID, entnode.FieldNodeType,
		entnode.FieldEnabled, entnode.FieldIsHidden, entnode.FieldNodeGroupIds, entnode.FieldTags,
	).All(ctx)
	if err != nil {
		return nil, err
	}
	byNode := make(map[int64]*ent.AlyraBinding, len(bindings))
	for _, binding := range bindings {
		byNode[binding.NodeID] = binding
	}
	listeners := make(map[listenerKey][]*ent.Node)
	for _, n := range nodes {
		n.Edges.AlyraBinding = byNode[n.ID]
		delete(byNode, n.ID)
		key := listenerKey{n.Protocol, n.ProtocolID}
		listeners[key] = append(listeners[key], n)
	}
	if len(byNode) != 0 {
		return nil, node.ErrServerBusy
	}
	return listeners, nil
}

func projectAlyraListener(nodes []*ent.Node) (*alyraListener, error) {
	if len(nodes) == 0 {
		return nil, nil
	}
	type transition struct {
		NodeID    int64
		ServiceID string
		Verify    bool
		UpdatedAt int64
	}
	services := make(map[string]string)
	var plain []int64
	var pending []transition
	var routes []alyraRoute
	protected := false
	for _, n := range nodes {
		binding := n.Edges.AlyraBinding
		if binding != nil && (binding.VerifySvcID || binding.SvcIDPending) {
			protected = true
			if binding.SvcIDPending {
				pending = append(pending, transition{n.ID, binding.ForwardID, binding.VerifySvcID, binding.UpdatedAt.UnixNano()})
			}
			if !n.Enabled {
				continue
			}
			id := binding.ForwardID
			if n.NodeType == "front" || len(id) == 0 || len(id) > 128 || !utf8.ValidString(id) {
				return nil, fmt.Errorf("invalid Alyra ingress binding for node %d", n.ID)
			}
			if _, exists := services[id]; exists {
				return nil, fmt.Errorf("ambiguous Alyra service for node %d", n.ID)
			}
			services[id] = strconv.FormatInt(n.ID, 10)
			// A transition reserves the service but grants neither form of admission.
			if !binding.SvcIDPending {
				routes = append(routes, alyraRoute{node: n, serviceID: id})
			}
		} else if n.Enabled && n.NodeType != "front" {
			plain = append(plain, n.ID)
			routes = append(routes, alyraRoute{node: n})
		}
	}
	if !protected {
		return nil, nil
	}
	// Nodes arrive in ID order. Exchanging two unchecked routes must invalidate
	// their old permissions even if allow_plain stays true.
	data, err := json.Marshal(struct {
		Services map[string]string
		Plain    []int64
		Pending  []transition
	}{services, plain, pending})
	if err != nil {
		return nil, err
	}
	return &alyraListener{
		ingress: &types.AlyraIngress{Services: services, AllowPlain: len(plain) > 0, Revision: tool.GenerateETag(data)},
		routes:  routes,
	}, nil
}

func loadAlyraListener(ctx context.Context, svcCtx *svc.ServiceContext, serverID int64, protocol, protocolID string) (*alyraListener, error) {
	nodes, err := alyraNodes(ctx, svcCtx.Store.Ent(), serverID, entnode.Protocol(protocol), entnode.ProtocolID(protocolID))
	if err != nil {
		return nil, err
	}
	selected := nodes[listenerKey{protocol, protocolID}]
	// A case-insensitive database must not send a non-canonical selector to
	// the unchecked fallback when it matched a protected binding.
	if len(nodes) > 1 || (len(nodes) != 0 && len(selected) == 0) {
		return nil, fmt.Errorf("ambiguous listener selector %s:%s", protocol, protocolID)
	}
	return projectAlyraListener(selected)
}

// AlyraPolicyRevision returns the exact revision required for a receiver acknowledgment.
// An empty revision means the listener has no ingress policy.
func AlyraPolicyRevision(ctx context.Context, svcCtx *svc.ServiceContext, serverID int64, protocol, protocolID string) (string, error) {
	listener, err := loadAlyraListener(ctx, svcCtx, serverID, protocol, protocolID)
	if err != nil || listener == nil {
		return "", err
	}
	return listener.ingress.Revision, nil
}

// QueryServerDownlinkConfig projects the same ingress state for JSON polling and SSE.
func QueryServerDownlinkConfig(ctx context.Context, svcCtx *svc.ServiceContext, req *types.QueryServerConfigRequest) (*types.QueryServerConfigResponse, error) {
	config, err := NewQueryServerProtocolConfigLogic(ctx, svcCtx).QueryServerProtocolConfig(req)
	if err != nil || len(config.Protocols) == 0 {
		return config, err
	}
	listeners, err := alyraNodes(ctx, svcCtx.Store.Ent(), req.ServerID)
	if err != nil {
		return nil, err
	}
	for i, protocol := range config.Protocols {
		listener, err := projectAlyraListener(listeners[listenerKey{protocol.Type, protocol.Id}])
		if err != nil {
			return nil, err
		}
		if listener != nil {
			config.Protocols[i].AlyraIngress = listener.ingress
		}
	}
	return config, nil
}
