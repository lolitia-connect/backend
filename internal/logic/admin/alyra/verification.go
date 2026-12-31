package alyra

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/perfect-panel/server/ent"
	entbinding "github.com/perfect-panel/server/ent/alyrabinding"
	entnode "github.com/perfect-panel/server/ent/node"
	"github.com/perfect-panel/server/internal/logic/alyraack"
	"github.com/perfect-panel/server/internal/logic/server"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/repository"
	remote "github.com/perfect-panel/server/pkg/alyra"
)

func (l *Logic) binding(nodeID int64) (*ent.AlyraBinding, error) {
	b, err := l.svc.Store.Ent().AlyraBinding.Query().Where(entbinding.NodeID(nodeID)).Only(l.ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	return b, err
}

func guarded(b *ent.AlyraBinding) bool {
	return b != nil && (b.VerifySvcID || b.SvcIDPending)
}

func nextRevision(b *ent.AlyraBinding) time.Time {
	now := time.Now().UTC().Truncate(time.Millisecond)
	if !now.After(b.UpdatedAt) {
		return b.UpdatedAt.Add(time.Millisecond)
	}
	return now
}

func compatibleNetwork(p *node.Protocol, forward string) bool {
	var network string
	switch p.Type {
	case "trojan", "vless", "vmess", "anytls":
		network = "tcp"
	case "hysteria", "hysteria2", "tuic":
		network = "udp"
	case "shadowsocks", "nowhere":
		network = p.Network
	case "mieru":
		network = p.Transport
		if network == "" {
			network = "tcp"
		}
	default:
		return false
	}
	switch strings.ToLower(strings.TrimSpace(network)) {
	case "tcp":
		return forward == "tcp" || forward == "tcp_udp"
	case "udp", "quic":
		return forward == "udp" || forward == "tcp_udp"
	case "", "mix", "both", "tcp,udp", "tcp+udp":
		return forward == "tcp" || forward == "udp" || forward == "tcp_udp"
	default:
		return false
	}
}

func (l *Logic) checkInbound(data *node.Node, protocol string, port int) error {
	p, err := inbound(l.ctx, l.svc.Store, data)
	if err != nil {
		return err
	}
	if port != int(p.Port) {
		return inputError(fmt.Sprintf("Alyra target port %d does not match listener port %d; use automatic port selection or match the listener", port, p.Port))
	}
	if !compatibleNetwork(p, protocol) {
		return inputError("the Alyra transport must match the selected listener")
	}
	if l.svc.Redis == nil || !alyraack.Usable(l.ctx, l.svc.Redis, data.ServerId, data.Protocol, data.ProtocolId) {
		return inputError("service ID verification requires a recent report from a capable ppnode inbound")
	}
	return nil
}

func (l *Logic) checkUnique(data *node.Node, base, forwardID string) error {
	bound, err := l.svc.Store.Ent().AlyraBinding.Query().Where(
		entbinding.NodeIDNEQ(data.Id), entbinding.ForwardID(forwardID),
		entbinding.Or(entbinding.APIURL(base), entbinding.HasNodeWith(
			entnode.ServerID(data.ServerId), entnode.Protocol(data.Protocol), entnode.ProtocolID(data.ProtocolId))),
	).Exist(l.ctx)
	if err != nil {
		return err
	}
	if bound {
		return inputError("this Alyra forward or service ID is already bound on this inbound")
	}
	return nil
}

func senderMatches(s *remote.Service, enabled bool) bool {
	return s.ProxyProtocolV2 == enabled && s.IncludeSvcID == enabled
}

func (l *Logic) send(client *remote.Client, current *remote.Service, enabled bool, targetPort int) (*remote.Service, error) {
	if enabled && !current.ProxyProtocolSupported {
		return nil, inputError("the selected Alyra route does not support PROXY protocol v2")
	}
	if senderMatches(current, enabled) && current.TargetPort == targetPort {
		return current, nil
	}
	before := remote.ServicePatch{ProxyProtocolV2: &current.ProxyProtocolV2, IncludeSvcID: &current.IncludeSvcID}
	patch := remote.ServicePatch{ProxyProtocolV2: &enabled, IncludeSvcID: &enabled}
	if current.TargetPort != targetPort {
		before.TargetPort, patch.TargetPort = uint16(current.TargetPort), uint16(targetPort)
	}
	if err := client.UpdateService(l.ctx, current.ID, before, patch); err != nil {
		return nil, remoteError(err)
	}
	actual, err := client.Service(l.ctx, current.ID)
	if err != nil {
		return nil, remoteError(err)
	}
	if actual.TargetPort != targetPort || !senderMatches(actual, enabled) {
		return nil, remoteError(errors.New("Alyra did not apply the requested target port and PROXY protocol settings"))
	}
	return actual, nil
}

func (l *Logic) invalidatePolicy(serverID int64) error {
	if l.svc.Redis == nil {
		return inputError("cannot publish the service ID policy without Redis")
	}
	return node.InvalidateServerCaches(l.ctx, l.svc.Redis, serverID)
}

// A real write takes the row lock even on MySQL without clientFoundRows. An
// unconfirmed transition rolls back, preserving the exact pause revision.
func (l *Logic) lockBinding(store repository.Store, b *ent.AlyraBinding) error {
	return store.Ent().AlyraBinding.UpdateOneID(b.ID).Where(bindingSnapshot(b)...).
		SetUpdatedAt(b.UpdatedAt.Add(time.Millisecond)).Exec(l.ctx)
}

var errPending = errors.New("service ID transition pending; retry synchronization after ppnode and Alyra have applied it")

func (l *Logic) acknowledged(n *node.Node, b *ent.AlyraBinding) bool {
	if l.svc.Redis == nil {
		return false
	}
	revision, err := server.AlyraPolicyRevision(l.ctx, l.svc, n.ServerId, n.Protocol, n.ProtocolId)
	if err != nil || revision == "" {
		return false
	}
	var expectedNode string
	if n.Enabled == nil || *n.Enabled {
		expectedNode = strconv.FormatInt(b.NodeID, 10)
	}
	return alyraack.Applied(l.ctx, l.svc.Redis, n.ServerId, n.Protocol, n.ProtocolId, b.ForwardID, expectedNode, revision)
}

// Only a committed pause may precede a sender PATCH. If either confirmation
// fails, retry from the persisted intent, never from the unprotected path.
func (l *Logic) reconcile(client *remote.Client, n *node.Node, b *ent.AlyraBinding, plan *senderPlan, detach bool) error {
	if !b.SvcIDPending || !l.acknowledged(n, b) {
		return errPending
	}
	enabled := b.VerifySvcID && !detach
	if plan != nil && (enabled || plan.targetPort != plan.before.TargetPort) {
		if err := l.checkInbound(n, plan.before.Protocol, plan.targetPort); err != nil {
			return err
		}
	}
	err := l.svc.Store.InTx(l.ctx, func(store repository.Store) error {
		if err := l.lockBinding(store, b); err != nil {
			return err
		}
		current, err := client.Service(l.ctx, b.ForwardID)
		if err != nil {
			return remoteError(err)
		}
		targetPort := current.TargetPort
		if plan != nil {
			before := plan.before
			targetPort = plan.targetPort
			if !senderMatches(current, enabled) && (before.ProxyProtocolV2 != current.ProxyProtocolV2 || before.IncludeSvcID != current.IncludeSvcID) {
				return inputError("Alyra PROXY settings changed during synchronization; refresh and retry")
			}
			if current.TargetPort != before.TargetPort && current.TargetPort != targetPort {
				return inputError("Alyra target port changed during synchronization; refresh and retry")
			}
			if (enabled || targetPort != current.TargetPort) && (!current.Enabled || current.Paused || current.ChainDisabled || current.Protocol != before.Protocol) {
				return inputError("the selected Alyra forward changed during synchronization")
			}
		}
		actual, err := l.send(client, current, enabled, targetPort)
		if err != nil {
			return err
		}
		if plan != nil {
			plan.before.TargetPort = actual.TargetPort
			plan.before.ProxyProtocolV2, plan.before.IncludeSvcID = enabled, enabled
		}
		if !actual.ProxyProtocolReady || (enabled && (!actual.ProxyProtocolSupported || !actual.Enabled || actual.Paused || actual.ChainDisabled || actual.Protocol != current.Protocol)) {
			return errPending
		}
		if detach {
			return store.Ent().AlyraBinding.UpdateOneID(b.ID).SetUpdatedAt(b.UpdatedAt).Exec(l.ctx)
		}
		return store.Ent().AlyraBinding.UpdateOneID(b.ID).SetSvcIDPending(false).SetUpdatedAt(nextRevision(b)).Exec(l.ctx)
	})
	if err != nil {
		return fmt.Errorf("Alyra forward %s remains paused: %w", b.ForwardID, err)
	}
	if !detach {
		return l.invalidatePolicy(n.ServerId)
	}
	return nil
}
