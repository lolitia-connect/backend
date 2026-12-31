package alyra

import (
	"errors"
	"time"

	"github.com/perfect-panel/server/ent"
	entbinding "github.com/perfect-panel/server/ent/alyrabinding"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/types"
	remote "github.com/perfect-panel/server/pkg/alyra"
)

// Retiring a protected service never creates an intervening plain binding. The
// original binding remains paused until the caller commits removal/replacement.
func (l *Logic) retire(client *remote.Client, base string, b *ent.AlyraBinding, n *node.Node, deleting bool) (*ent.AlyraBinding, error) {
	if b.APIURL != base {
		return nil, inputError("the node is bound to another Alyra API address")
	}
	if !b.SvcIDPending {
		var err error
		b, err = l.svc.Store.Ent().AlyraBinding.UpdateOneID(b.ID).Where(bindingSnapshot(b)...).
			SetSvcIDPending(true).SetUpdatedAt(nextRevision(b)).Save(l.ctx)
		if err != nil {
			return nil, err
		}
		if err := l.invalidatePolicy(n.ServerId); err != nil {
			return nil, err
		}
	}
	deadline := time.After(4 * time.Second)
	for {
		if deleting {
			if l.acknowledged(n, b) {
				return b, nil
			}
		} else if err := l.reconcile(client, n, b, nil, true); err == nil {
			return b, nil
		} else if !errors.Is(err, errPending) {
			return nil, remoteError(err)
		}
		select {
		case <-deadline:
			return nil, inputError("waiting for the receiver and Alyra to apply this change; retry this operation")
		case <-l.ctx.Done():
			return nil, l.ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (l *Logic) Unbind(req *types.UnbindAlyraRequest) error {
	b, err := l.binding(req.NodeID)
	if err != nil || b == nil {
		return err
	}
	return l.unbind(b, nil)
}

func (l *Logic) unbind(b *ent.AlyraBinding, edit *node.Node) error {
	n, err := l.svc.Store.Node().FindOneNode(l.ctx, b.NodeID)
	if err != nil {
		return err
	}
	if guarded(b) {
		config, client, err := l.client()
		if err != nil {
			return err
		}
		b, err = l.retire(client, config.APIURL, b, n, false)
		if err != nil {
			return err
		}
	}
	err = l.svc.Store.InTx(l.ctx, func(store repository.Store) error {
		count, err := store.Ent().AlyraBinding.Delete().Where(bindingSnapshot(b)...).Exec(l.ctx)
		if err != nil {
			return err
		}
		if count == 0 {
			return inputError("binding changed while saving; reopen the node and try again")
		}
		if edit != nil {
			return store.Node().UpdateNode(l.ctx, edit)
		}
		return nil
	})
	if err == nil {
		l.invalidate(n.ServerId)
	}
	return err
}

func (l *Logic) DeleteNode(nodeID int64) error {
	b, err := l.binding(nodeID)
	if err != nil {
		return err
	}
	if b == nil {
		return l.svc.Store.Node().DeleteNode(l.ctx, nodeID)
	}
	config, client, err := l.client()
	if err != nil {
		return err
	}
	if b.APIURL != config.APIURL {
		return inputError("the node is bound to another Alyra API address")
	}
	if guarded(b) {
		n, err := l.svc.Store.Node().FindOneNode(l.ctx, nodeID)
		if err != nil {
			return err
		}
		b, err = l.retire(client, config.APIURL, b, n, true)
		if err != nil {
			return err
		}
	}
	return l.svc.Store.InTx(l.ctx, func(store repository.Store) error {
		if err := l.lockBinding(store, b); err != nil {
			return err
		}
		if err := store.Node().DeleteNode(l.ctx, nodeID); err != nil {
			return err
		}
		if err := client.Delete(l.ctx, b.ForwardID); err != nil {
			return remoteError(err)
		}
		return nil
	})
}

func (l *Logic) Sync(req *types.SyncAlyraRequest) (*types.AlyraSyncResponse, error) {
	if req.VerifySvcID != nil && req.NodeID <= 0 {
		return nil, inputError("select a single node when changing service ID verification")
	}
	config, client, err := l.client()
	if err != nil {
		return nil, err
	}
	query := l.svc.Store.Ent().AlyraBinding.Query().Where(entbinding.APIURL(config.APIURL))
	if req.NodeID != 0 {
		query.Where(entbinding.NodeID(req.NodeID))
	}
	bindings, err := query.All(l.ctx)
	if err != nil {
		return nil, err
	}
	if req.VerifySvcID != nil && len(bindings) == 0 {
		return nil, inputError("the selected node has no binding on this Alyra API")
	}
	services, err := client.Services(l.ctx)
	if err != nil {
		return nil, remoteError(err)
	}
	sessions, err := client.Sessions(l.ctx)
	if err != nil {
		return nil, remoteError(err)
	}
	serviceByID := make(map[string]*remote.Service, len(services))
	for i := range services {
		serviceByID[services[i].ID] = &services[i]
	}
	entries := make(map[string]*remote.Session, len(sessions))
	for i := range sessions {
		entries[sessions[i].SessionID] = &sessions[i]
	}
	result := &types.AlyraSyncResponse{Errors: []types.AlyraSyncError{}}
	for _, b := range bindings {
		entry := &forwardEntry{Session: entries[b.SessionID], service: serviceByID[b.ForwardID]}
		var failure error
		if entry.Session == nil || entry.ServiceID != b.ForwardID || entry.service == nil {
			failure = errors.New("forward or session is missing; rebind an active session")
		} else if guarded(b) || req.VerifySvcID != nil {
			entry.service, failure = client.Service(l.ctx, b.ForwardID)
		}
		if failure == nil {
			failure = l.saveEndpoint(client, b.NodeID, bindingEdit{previous: b, base: config.APIURL, entry: entry, verify: req.VerifySvcID})
		}
		if failure != nil {
			result.Errors = append(result.Errors, types.AlyraSyncError{NodeID: b.NodeID, Message: failure.Error()})
			continue
		}
		result.Updated++
	}
	return result, nil
}
