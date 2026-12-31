package alyra

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/types"
	remote "github.com/perfect-panel/server/pkg/alyra"
)

type bindingEdit struct {
	previous     *ent.AlyraBinding
	entry        *forwardEntry
	base         string
	manual       bool
	port         uint16
	group        *string
	verify       *bool
	insert       bool
	endpointOnly bool
}

func (l *Logic) Bind(req *types.BindAlyraRequest) error {
	previous, err := l.binding(req.NodeID)
	if err != nil {
		return err
	}
	config, client, err := l.client()
	if err != nil {
		return err
	}
	entry, err := selectSession(l.ctx, client, req.ForwardID, req.SessionID)
	if err != nil {
		return remoteError(err)
	}
	return l.saveEndpoint(client, req.NodeID, bindingEdit{previous: previous, base: config.APIURL, entry: entry, verify: req.VerifySvcID})
}

func (l *Logic) saveEndpoint(client *remote.Client, nodeID int64, edit bindingEdit) error {
	data, err := l.svc.Store.Node().FindOneNode(l.ctx, nodeID)
	if err != nil {
		return err
	}
	edit.endpointOnly = true
	edit.manual = data.NodeType == "front" || data.ServerId == 0 || data.Protocol == "" || data.ProtocolId == ""
	if b := edit.previous; b != nil && b.APIURL == edit.base && b.ForwardID == edit.entry.ServiceID {
		edit.manual = b.TargetPortManual
		if b.SvcIDPending && (b.VerifySvcID || !edit.manual) {
			// A pending verified port was validated against this listener, even in manual mode.
			_, edit.port, err = targetPort(l.ctx, l.svc.Store, data, false, nil)
			if err != nil {
				return err
			}
		}
	}
	return l.saveEntry(client, data, edit)
}

func (l *Logic) UpdateNode(data *node.Node, change *types.AlyraBindingUpdate) error {
	previous, err := l.binding(data.Id)
	if err != nil {
		return err
	}
	if change != nil {
		if err := l.svc.Validate(change); err != nil {
			return inputError(err.Error())
		}
		if change.Action == "bind" && (change.ForwardID == "" || change.SessionID == "") {
			return inputError("select an active forwarding session")
		}
		if change.Action != "create" && change.Create != nil {
			return inputError("forward creation details require the create action")
		}
		if change.Action == "sync" || change.Action == "unbind" {
			if previous == nil || (change.ForwardID != "" && change.ForwardID != previous.ForwardID) || (change.SessionID != "" && change.SessionID != previous.SessionID) {
				return inputError("binding changed while saving; reopen the node and try again")
			}
		}
		switch change.Action {
		case "unbind":
			if change.VerifySvcID != nil && *change.VerifySvcID {
				return inputError("cannot verify a service ID without an Alyra binding")
			}
			return l.unbind(previous, data)
		case "create":
			if previous != nil || change.Create == nil || change.ForwardID != "" || change.SessionID != "" || change.GroupName != nil || change.TargetPortManual != nil || change.TargetPort != nil {
				return inputError("create a new forward only for an unbound node")
			}
			return l.createForward(data, change.Create, change.VerifySvcID, false)
		}
	}
	if previous == nil && change == nil {
		return l.svc.Store.Node().UpdateNode(l.ctx, data)
	}
	config, client, err := l.client()
	if err != nil {
		return err
	}
	var forwardID, sessionID string
	if change != nil && change.Action == "bind" {
		forwardID, sessionID = change.ForwardID, change.SessionID
	} else {
		if previous == nil || previous.APIURL != config.APIURL {
			return inputError("the node is bound to another Alyra API address")
		}
		forwardID, sessionID = previous.ForwardID, previous.SessionID
	}
	entry, err := selectSession(l.ctx, client, forwardID, sessionID)
	if err != nil {
		return remoteError(err)
	}
	manual := previous != nil && previous.APIURL == config.APIURL && previous.ForwardID == forwardID && previous.TargetPortManual
	edit := bindingEdit{previous: previous, base: config.APIURL, entry: entry}
	var requested *uint16
	if change != nil {
		edit.verify, edit.group, requested = change.VerifySvcID, change.GroupName, change.TargetPort
		if change.TargetPortManual != nil {
			manual = *change.TargetPortManual
		}
	}
	edit.manual, edit.port, err = targetPort(l.ctx, l.svc.Store, data, manual, requested)
	if err != nil {
		return err
	}
	return l.saveEntry(client, data, edit)
}

func (l *Logic) CreateNode(data *node.Node, options *types.AlyraNodeOptions) error {
	if options == nil || (options.Create == nil && (options.ForwardID == "" || options.SessionID == "")) || (options.Create != nil && (options.ForwardID != "" || options.SessionID != "" || options.GroupName != nil || options.TargetPort != nil || options.TargetPortManual)) {
		return inputError("select either an existing forwarding session or create a new forward")
	}
	if err := l.svc.Validate(options); err != nil {
		return inputError(err.Error())
	}
	if options.Create != nil {
		return l.createForward(data, options.Create, options.VerifySvcID, true)
	}
	config, client, err := l.client()
	if err != nil {
		return err
	}
	entry, err := selectSession(l.ctx, client, options.ForwardID, options.SessionID)
	if err != nil {
		return remoteError(err)
	}
	manual, port, err := targetPort(l.ctx, l.svc.Store, data, options.TargetPortManual, options.TargetPort)
	if err != nil {
		return err
	}
	return l.saveEntry(client, data, bindingEdit{base: config.APIURL, entry: entry, manual: manual, port: port, group: options.GroupName, verify: options.VerifySvcID, insert: true})
}

func (l *Logic) CreateForwardForNode(data *node.Node, input *types.CreateAlyraForward) error {
	return l.UpdateNode(data, &types.AlyraBindingUpdate{Action: "create", Create: input})
}

func (l *Logic) createForward(data *node.Node, input *types.CreateAlyraForward, verify *bool, insert bool) (err error) {
	if input.VerifySvcID != nil {
		if verify != nil && *verify != *input.VerifySvcID {
			return inputError("conflicting service ID verification settings")
		}
		verify = input.VerifySvcID
	}
	host := strings.TrimSpace(input.TargetHost)
	if host == "" || strings.ContainsAny(host, "/\\ \t\r\n@?#") || (strings.Contains(host, ":") && net.ParseIP(host) == nil) {
		return inputError("invalid Alyra target address")
	}
	group := strings.TrimSpace(input.GroupName)
	if len(group) > 255 {
		return inputError("Alyra group name exceeds 255 bytes")
	}
	requested := uint16(input.TargetPort)
	manual, port, err := targetPort(l.ctx, l.svc.Store, data, input.TargetPortManual, &requested)
	if err != nil {
		return err
	}
	if verify != nil && *verify {
		if err := l.checkInbound(data, input.Protocol, int(port)); err != nil {
			return err
		}
	}
	config, client, err := l.client()
	if err != nil {
		return err
	}
	created, err := client.Create(l.ctx, remote.CreateService{
		ChainID: input.ChainID, TargetHost: host, TargetPort: int(port),
		Protocol: input.Protocol, Remark: data.Name, GroupName: group,
		ProxyProtocolV2: verify, IncludeSvcID: verify,
	})
	if err != nil {
		return remoteError(err)
	}
	// Ownership transfers to the binding at commit. A later ACK failure must
	// leave the forward in place so that a retry can finish the transition.
	defer func() {
		if err == nil || errors.Is(err, errCommitted) {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 15*time.Second)
		defer cancel()
		if cleanupErr := client.Delete(cleanup, created.ID); cleanupErr != nil {
			err = remoteError(fmt.Errorf("could not roll back Alyra forward %s; remove it manually: %w", created.ID, cleanupErr))
		}
	}()
	service, err := client.Service(l.ctx, created.ID)
	if err != nil {
		return remoteError(err)
	}
	if verify != nil && (!senderMatches(service, *verify) || (*verify && (!service.ProxyProtocolSupported || service.TargetPort != int(port) || service.Protocol != input.Protocol))) {
		return inputError("Alyra did not confirm the requested service ID settings")
	}
	groupID := input.EntryGroupID
	if service.EntryGroupID != "" {
		groupID = service.EntryGroupID
	}
	session, err := client.Issue(l.ctx, created.ID, remote.IssueSession{EntryGroupID: groupID, RequestedPort: input.RequestedPort})
	if err != nil {
		return remoteError(err)
	}
	return l.saveEntry(client, data, bindingEdit{base: config.APIURL, entry: &forwardEntry{Session: session, service: service}, manual: manual, verify: verify, insert: insert})
}
