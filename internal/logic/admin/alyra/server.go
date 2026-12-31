package alyra

import (
	entbinding "github.com/perfect-panel/server/ent/alyrabinding"
	entnode "github.com/perfect-panel/server/ent/node"
	"github.com/perfect-panel/server/internal/model/node"
)

// Removing an inbound behind the binding manager would strand the linked
// sender or silently move a protected service onto a legacy listener.
func (l *Logic) ValidateServerChange(id int64, before, after []node.Protocol) error {
	nodes, err := l.svc.Store.Ent().Node.Query().Where(entnode.ServerID(id), entnode.HasAlyraBindingWith(
		entbinding.Or(entbinding.VerifySvcID(true), entbinding.SvcIDPending(true)),
	)).Select(entnode.FieldProtocol, entnode.FieldProtocolID).All(l.ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		var current, next *node.Protocol
		for i := range before {
			if before[i].Id == n.ProtocolID && before[i].Type == n.Protocol {
				current = &before[i]
			}
		}
		for i := range after {
			if after[i].Id == n.ProtocolID && after[i].Type == n.Protocol {
				next = &after[i]
			}
		}
		if current == nil || next == nil || !next.Enable || current.Port != next.Port ||
			compatibleNetwork(current, "tcp") != compatibleNetwork(next, "tcp") ||
			compatibleNetwork(current, "udp") != compatibleNetwork(next, "udp") {
			return inputError("disable service ID verification or remove the linked nodes before changing this inbound")
		}
	}
	return nil
}

func (l *Logic) SetEnabled(data *node.Node) error {
	if data.Enabled != nil && *data.Enabled {
		b, err := l.binding(data.Id)
		if err != nil {
			return err
		}
		if guarded(b) {
			return l.UpdateNode(data, nil)
		}
	}
	return l.svc.Store.Node().UpdateNode(l.ctx, data)
}
