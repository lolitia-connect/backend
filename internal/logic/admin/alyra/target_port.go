package alyra

import (
	"context"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/repository"
)

// A zero result in manual mode leaves the live Alyra target untouched.
func targetPort(ctx context.Context, store repository.Store, n *node.Node, manual bool, requested *uint16) (bool, uint16, error) {
	if manual || n.NodeType == "front" || n.ServerId == 0 || n.Protocol == "" || n.ProtocolId == "" {
		if requested == nil {
			return true, 0, nil
		}
		if *requested == 0 {
			return true, 0, inputError("invalid Alyra target port")
		}
		return true, *requested, nil
	}
	p, err := inbound(ctx, store, n)
	if err != nil {
		return false, 0, err
	}
	return false, p.Port, nil
}

func inbound(ctx context.Context, store repository.Store, n *node.Node) (*node.Protocol, error) {
	if n.NodeType == "front" || n.ServerId == 0 || n.Protocol == "" || n.ProtocolId == "" {
		return nil, inputError("Alyra service ID verification requires a server inbound")
	}
	s, err := store.Node().FindOneServer(ctx, n.ServerId)
	if ent.IsNotFound(err) {
		return nil, inputError("the selected server no longer exists")
	}
	if err != nil {
		return nil, err
	}
	protocols, err := s.UnmarshalProtocols()
	if err != nil {
		return nil, err
	}
	for _, p := range protocols {
		if p.Type == n.Protocol && p.Id == n.ProtocolId && p.Enable && p.Port != 0 {
			return &p, nil
		}
	}
	return nil, inputError("the selected server protocol has no active target port")
}
