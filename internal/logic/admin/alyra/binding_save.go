package alyra

import (
	"errors"
	"fmt"

	"github.com/perfect-panel/server/ent"
	entnode "github.com/perfect-panel/server/ent/node"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/repository"
	remote "github.com/perfect-panel/server/pkg/alyra"
)

var errCommitted = errors.New("binding saved; synchronization required")

func (l *Logic) saveEntry(client *remote.Client, data *node.Node, edit bindingEdit) error {
	service := edit.entry.service
	if !service.Enabled || service.ChainDisabled || service.Paused || service.ID != edit.entry.ServiceID ||
		(service.EntryGroupID != "" && service.EntryGroupID != edit.entry.EntryGroupID) {
		return inputError("the selected forward or entry is unavailable; rebind an active session")
	}
	host, port, err := edit.entry.Endpoint()
	if err != nil {
		return inputError(err.Error())
	}
	data.Port = port
	if service.TargetType != remote.TargetTypeNatGateway {
		data.Address = host
	}
	prev := edit.previous
	same := prev != nil && prev.ForwardID == service.ID && prev.APIURL == edit.base
	verify := prev != nil && prev.VerifySvcID
	if edit.verify != nil {
		verify = *edit.verify
	}
	managed := verify || (same && guarded(prev)) || (edit.verify != nil && !senderMatches(service, false))
	plan := senderPlan{before: *service, targetPort: service.TargetPort}
	portChanged := edit.port != 0 && int(edit.port) != service.TargetPort
	var listenerChanged, enabledChanged bool
	if managed || guarded(prev) {
		if err := l.checkUnique(data, edit.base, service.ID); err != nil {
			return err
		}
		if portChanged {
			if service.TargetPort < 1 || service.TargetPort > 65535 {
				return inputError("invalid Alyra target port")
			}
			plan.targetPort = int(edit.port)
		}
		if verify && !service.ProxyProtocolSupported {
			return inputError("the selected Alyra route does not support PROXY protocol v2")
		}
		var current *node.Node
		if !edit.insert {
			current, err = l.svc.Store.Node().FindOneNode(l.ctx, data.Id)
			if err != nil {
				return err
			}
			if current.ServerId != data.ServerId || current.NodeType != data.NodeType {
				return inputError("finish disabling service ID verification before changing the server or node type")
			}
			listenerChanged = current.Protocol != data.Protocol || current.ProtocolId != data.ProtocolId
			enabledChanged = data.Enabled != nil && current.Enabled != nil && *data.Enabled != *current.Enabled
		}
		if verify || !guarded(prev) || listenerChanged || portChanged {
			if err := l.checkInbound(data, service.Protocol, plan.targetPort); err != nil {
				return err
			}
		}
		if current != nil && guarded(prev) && !same {
			edit.previous, err = l.retire(client, edit.base, prev, current, false)
			if err != nil {
				return err
			}
		}
	}
	// Changing entries within one forward does not change svc_id.
	pending := managed && (!same || listenerChanged || portChanged || prev.SvcIDPending || prev.VerifySvcID != verify || !senderMatches(service, verify) || !service.ProxyProtocolReady)
	// Enabling a paused node changes the expected receiver mapping. Supersede
	// the disabled node's retry rather than waiting on its receipt inline.
	newPause := pending && (!same || listenerChanged || enabledChanged || !prev.SvcIDPending || prev.VerifySvcID != verify)
	if pending {
		// Publish the destination's paused policy before changing the target and sender together.
		edit.port = 0
	}
	var saved *ent.AlyraBinding
	err = l.saveWithForward(client, service, edit.port, edit.group, func(store repository.Store) error {
		if err := l.writeNode(store, data, edit); err != nil {
			return err
		}
		bindings := store.Ent().AlyraBinding
		if old := edit.previous; old != nil {
			update := bindings.UpdateOneID(old.ID).SetAPIURL(edit.base).SetForwardID(service.ID).
				SetSessionID(edit.entry.SessionID).SetTargetPortManual(edit.manual).SetVerifySvcID(verify).SetSvcIDPending(pending)
			if pending && !newPause {
				if err := l.lockBinding(store, old); err != nil {
					return err
				}
				update.SetUpdatedAt(old.UpdatedAt)
			} else {
				update.Where(bindingSnapshot(old)...).SetUpdatedAt(nextRevision(old))
			}
			saved, err = update.Save(l.ctx)
		} else {
			saved, err = bindings.Create().SetNodeID(data.Id).SetAPIURL(edit.base).SetForwardID(service.ID).
				SetSessionID(edit.entry.SessionID).SetTargetPortManual(edit.manual).
				SetVerifySvcID(verify).SetSvcIDPending(pending).Save(l.ctx)
		}
		return err
	})
	if ent.IsConstraintError(err) {
		return inputError("this Alyra forward or node is already bound")
	}
	if ent.IsNotFound(err) {
		return inputError("node or binding changed while saving; reopen the node and try again")
	}
	if err != nil {
		return err
	}
	if !pending {
		l.invalidate(data.ServerId)
		return nil
	}
	if err := l.invalidatePolicy(data.ServerId); err != nil {
		return fmt.Errorf("%w: %w", errCommitted, err)
	}
	if newPause {
		l.resumePending(saved, plan)
		return nil
	}
	if err := l.reconcile(client, data, saved, &plan, false); err != nil {
		if errors.Is(err, errPending) {
			l.resumePending(saved, plan)
			// A repeated node save has committed. Explicit binding sync must
			// still report that the sender or receiver has not caught up.
			if !edit.endpointOnly {
				return nil
			}
		}
		return fmt.Errorf("%w: %w", errCommitted, err)
	}
	return nil
}

func (l *Logic) writeNode(store repository.Store, data *node.Node, edit bindingEdit) error {
	if edit.insert {
		return store.Node().InsertNode(l.ctx, data)
	}
	if !edit.endpointOnly {
		return store.Node().UpdateNode(l.ctx, data)
	}
	update := store.Ent().Node.UpdateOneID(data.Id).Where(entnode.ServerID(data.ServerId), entnode.Protocol(data.Protocol), entnode.ProtocolID(data.ProtocolId)).SetPort(data.Port)
	if edit.entry.service.TargetType != remote.TargetTypeNatGateway {
		update.SetAddress(data.Address)
	}
	return update.Exec(l.ctx)
}
