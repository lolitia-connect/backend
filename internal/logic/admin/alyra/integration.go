package alyra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/perfect-panel/server/ent"
	entbinding "github.com/perfect-panel/server/ent/alyrabinding"
	entnode "github.com/perfect-panel/server/ent/node"
	"github.com/perfect-panel/server/ent/predicate"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	remote "github.com/perfect-panel/server/pkg/alyra"
	"github.com/perfect-panel/server/pkg/xerr"
	"go.uber.org/zap"
)

const configKey = "AlyraConnection"

type connection struct {
	APIURL         string `json:"api_url"`
	APIKey         string `json:"api_key"`
	LegacyAPIToken string `json:"api_token,omitempty"`
}

type Logic struct {
	ctx context.Context
	svc *svc.ServiceContext
}

func NewLogic(ctx context.Context, service *svc.ServiceContext) *Logic {
	return &Logic{ctx: ctx, svc: service}
}
func inputError(message string) error { return xerr.NewErrCodeMsg(xerr.InvalidParams, message) }
func remoteError(err error) error     { return xerr.NewErrMsg(err.Error()) }

func loadConnection(ctx context.Context, store repository.Store) (connection, error) {
	row, err := store.System().FindByCategoryKey(ctx, "alyra", configKey)
	if ent.IsNotFound(err) {
		row, err = store.System().FindByCategoryKey(ctx, "nekoproxy", "NekoproxyConnection")
		if ent.IsNotFound(err) {
			return connection{}, nil
		}
	}
	if err != nil {
		return connection{}, err
	}
	var config connection
	if err := json.Unmarshal([]byte(row.Value), &config); err != nil {
		return connection{}, err
	}
	if config.APIKey == "" {
		config.APIKey = config.LegacyAPIToken
	}
	config.LegacyAPIToken = ""
	return config, nil
}

func (l *Logic) Config() (*types.AlyraConfig, error) {
	config, err := loadConnection(l.ctx, l.svc.Store)
	if err != nil {
		return nil, err
	}
	return &types.AlyraConfig{APIURL: config.APIURL, HasAPIKey: config.APIKey != ""}, nil
}

func (l *Logic) UpdateConfig(req *types.UpdateAlyraConfigRequest) error {
	base, err := remote.NormalizeURL(req.APIURL)
	if err != nil {
		return inputError(err.Error())
	}
	old, err := loadConnection(l.ctx, l.svc.Store)
	if err != nil {
		return err
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" {
		if base != old.APIURL {
			return inputError("enter an API key when changing the API address")
		}
		apiKey = old.APIKey
	}
	client, err := remote.New(base, apiKey)
	if err != nil {
		return inputError(err.Error())
	}
	if err := client.Check(l.ctx); err != nil {
		return remoteError(err)
	}
	payload, err := json.Marshal(connection{APIURL: base, APIKey: apiKey})
	if err != nil {
		return err
	}
	return l.svc.Store.System().UpsertByCategoryKey(l.ctx, "alyra", configKey, string(payload), "string", "Alyra API connection")
}

func (l *Logic) client() (connection, *remote.Client, error) {
	config, err := loadConnection(l.ctx, l.svc.Store)
	if err != nil {
		return config, nil, err
	}
	if config.APIURL == "" || config.APIKey == "" {
		return config, nil, inputError("configure the Alyra API address and key first")
	}
	client, err := remote.New(config.APIURL, config.APIKey)
	if err != nil {
		return config, nil, inputError(err.Error())
	}
	return config, client, nil
}

func bindingInfo(b *ent.AlyraBinding) *types.AlyraBinding {
	if b == nil {
		return nil
	}
	return &types.AlyraBinding{NodeID: b.NodeID, APIURL: b.APIURL, ForwardID: b.ForwardID, SessionID: b.SessionID, TargetPortManual: b.TargetPortManual}
}

func (l *Logic) NodeEntry(nodeID int64) (*types.AlyraNodeEntry, error) {
	n, err := l.svc.Store.Ent().Node.Query().Where(entnode.ID(nodeID)).WithAlyraBinding().Only(l.ctx)
	if err != nil {
		return nil, err
	}
	return &types.AlyraNodeEntry{Binding: bindingInfo(n.Edges.AlyraBinding), Address: n.Address, Port: n.Port}, nil
}

func (l *Logic) State() (*types.AlyraState, error) {
	config, client, err := l.client()
	if err != nil {
		return nil, err
	}
	bindings, err := l.svc.Store.Ent().AlyraBinding.Query().Order(entbinding.ByNodeID()).All(l.ctx)
	if err != nil {
		return nil, err
	}
	state := &types.AlyraState{APIURL: config.APIURL, Forwards: []types.AlyraForward{}, Chains: []types.AlyraChain{}, Groups: []types.AlyraEntryGroup{}, Bindings: []types.AlyraBinding{}}
	for _, binding := range bindings {
		state.Bindings = append(state.Bindings, *bindingInfo(binding))
	}
	services, err := client.Services(l.ctx)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	sessions, err := client.Sessions(l.ctx)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	chains, err := client.Chains(l.ctx)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	groups, err := client.Groups(l.ctx)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	byService := make(map[string][]types.AlyraSession)
	for _, session := range sessions {
		host, port, _ := session.Endpoint()
		byService[session.ServiceID] = append(byService[session.ServiceID], types.AlyraSession{ID: session.SessionID, Address: host, Port: int(port), Status: session.Status, GroupID: session.EntryGroupID})
	}
	for _, service := range services {
		entries := byService[service.ID]
		if entries == nil {
			entries = []types.AlyraSession{}
		}
		state.Forwards = append(state.Forwards, types.AlyraForward{
			ID: service.ID, Name: service.Remark, TargetType: service.TargetType, GroupName: service.GroupName, TeamID: service.TeamID,
			ChainID: service.ChainID, ChainName: service.ChainName, EntryGroupID: service.EntryGroupID, Protocol: service.Protocol,
			TargetHost: service.TargetHost, TargetPort: service.TargetPort,
			Enabled: service.Enabled && !service.ChainDisabled, Paused: service.Paused, Sessions: entries,
		})
	}
	for _, chain := range chains {
		state.Chains = append(state.Chains, types.AlyraChain{ID: chain.ID, Name: chain.Name})
	}
	for _, group := range groups {
		state.Groups = append(state.Groups, types.AlyraEntryGroup{ID: group.ID, Name: group.Name, ListenHost: group.ListenHost, PortStart: group.PortStart, PortEnd: group.PortEnd})
	}
	return state, nil
}

type forwardEntry struct {
	*remote.Session
	service *remote.Service
}

func selectSession(ctx context.Context, client *remote.Client, forwardID, sessionID string) (*forwardEntry, error) {
	service, err := client.Service(ctx, forwardID)
	if err != nil {
		return nil, err
	}
	if !service.Enabled || service.Paused || service.ChainDisabled {
		return nil, errors.New("the selected forward or its chain is disabled or paused")
	}
	sessions, err := client.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	for _, session := range sessions {
		if session.ServiceID == forwardID && session.SessionID == sessionID {
			if service.EntryGroupID != "" && session.EntryGroupID != service.EntryGroupID {
				return nil, errors.New("the selected forwarding session uses a different entry group; refresh and select an active session")
			}
			if _, _, err := session.Endpoint(); err != nil {
				return nil, err
			}
			return &forwardEntry{Session: &session, service: service}, nil
		}
	}
	return nil, errors.New("the selected forwarding session no longer exists; refresh and select an active session")
}

func saveBinding(ctx context.Context, client *ent.Client, nodeID int64, base, forwardID, sessionID string, manual bool) error {
	binding, err := client.AlyraBinding.Query().Where(entbinding.NodeID(nodeID)).Only(ctx)
	if ent.IsNotFound(err) {
		return client.AlyraBinding.Create().SetNodeID(nodeID).SetAPIURL(base).SetForwardID(forwardID).SetSessionID(sessionID).SetTargetPortManual(manual).Exec(ctx)
	}
	if err != nil {
		return err
	}
	update := client.AlyraBinding.UpdateOneID(binding.ID).SetAPIURL(base).SetForwardID(forwardID).SetSessionID(sessionID)
	if binding.APIURL != base || binding.ForwardID != forwardID {
		update.SetTargetPortManual(manual)
	}
	return update.Exec(ctx)
}

func (l *Logic) Bind(req *types.BindAlyraRequest) error {
	config, client, err := l.client()
	if err != nil {
		return err
	}
	session, err := selectSession(l.ctx, client, req.ForwardID, req.SessionID)
	if err != nil {
		return remoteError(err)
	}
	host, port, err := session.Endpoint()
	if err != nil {
		return inputError(err.Error())
	}
	var serverID int64
	err = l.svc.Store.InTx(l.ctx, func(store repository.Store) error {
		n, err := store.Ent().Node.Get(l.ctx, req.NodeID)
		if err != nil {
			return err
		}
		serverID = n.ServerID
		manual := n.NodeType == "front" || n.ServerID == 0 || n.Protocol == "" || n.ProtocolID == ""
		if err := saveBinding(l.ctx, store.Ent(), n.ID, config.APIURL, req.ForwardID, req.SessionID, manual); err != nil {
			return err
		}
		update := store.Ent().Node.UpdateOneID(n.ID).SetPort(port)
		if session.service.TargetType != remote.TargetTypeNatGateway {
			update.SetAddress(host)
		}
		return update.Exec(l.ctx)
	})
	if ent.IsConstraintError(err) {
		return inputError("this Alyra forward is already bound to another node")
	}
	if ent.IsNotFound(err) {
		return inputError("the selected node no longer exists")
	}
	if err == nil {
		l.invalidate(serverID)
	}
	return err
}

func (l *Logic) Unbind(req *types.UnbindAlyraRequest) error {
	_, err := l.svc.Store.Ent().AlyraBinding.Delete().Where(entbinding.NodeID(req.NodeID)).Exec(l.ctx)
	return err
}

func (l *Logic) DeleteForwardForNode(nodeID int64) error {
	binding, err := l.svc.Store.Ent().AlyraBinding.Query().
		Where(entbinding.NodeID(nodeID)).Only(l.ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	config, client, err := l.client()
	if err != nil {
		return err
	}
	if binding.APIURL != config.APIURL {
		return inputError("the node is bound to a different Alyra API address")
	}
	if err := client.Delete(l.ctx, binding.ForwardID); err != nil {
		return remoteError(err)
	}
	return nil
}

func (l *Logic) DeleteForward(req *types.DeleteAlyraForwardRequest) error {
	config, client, err := l.client()
	if err != nil {
		return err
	}
	bound, err := l.svc.Store.Ent().AlyraBinding.Query().
		Where(entbinding.APIURL(config.APIURL), entbinding.ForwardID(req.ForwardID)).
		Exist(l.ctx)
	if err != nil {
		return err
	}
	if bound {
		return inputError("unbind this Alyra forward from its node before deleting it")
	}
	if err := client.Delete(l.ctx, req.ForwardID); err != nil {
		return remoteError(err)
	}
	return nil
}

func (l *Logic) Sync(req *types.SyncAlyraRequest) (*types.AlyraSyncResponse, error) {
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
	services, err := client.Services(l.ctx)
	if err != nil {
		return nil, remoteError(err)
	}
	sessions, err := client.Sessions(l.ctx)
	if err != nil {
		return nil, remoteError(err)
	}
	serviceByID := make(map[string]remote.Service, len(services))
	for _, service := range services {
		serviceByID[service.ID] = service
	}
	entries := make(map[string]remote.Session)
	for _, session := range sessions {
		entries[session.SessionID] = session
	}
	result := &types.AlyraSyncResponse{Errors: []types.AlyraSyncError{}}
	for _, binding := range bindings {
		session, exists := entries[binding.SessionID]
		service, serviceExists := serviceByID[binding.ForwardID]
		host, port, failure := session.Endpoint()
		if !exists || session.ServiceID != binding.ForwardID || !serviceExists || !service.Enabled || service.Paused || service.ChainDisabled {
			failure = errors.New("forward or session is missing, disabled or paused; rebind an active session")
		}
		var serverID int64
		if failure == nil {
			failure = l.svc.Store.InTx(l.ctx, func(store repository.Store) error {
				n, err := store.Ent().Node.Get(l.ctx, binding.NodeID)
				if err != nil {
					return err
				}
				serverID = n.ServerID
				update := store.Ent().Node.Update().Where(entnode.ID(n.ID), entnode.HasAlyraBindingWith(entbinding.ID(binding.ID), entbinding.APIURL(config.APIURL), entbinding.ForwardID(binding.ForwardID), entbinding.SessionID(binding.SessionID))).SetPort(port)
				if service.TargetType != remote.TargetTypeNatGateway {
					update.SetAddress(host)
				}
				count, err := update.Save(l.ctx)
				if err != nil {
					return err
				}
				if count == 0 {
					return errors.New("binding changed during synchronization; refresh and retry")
				}
				return nil
			})
		}
		if failure != nil {
			result.Errors = append(result.Errors, types.AlyraSyncError{NodeID: binding.NodeID, Message: failure.Error()})
			continue
		}
		result.Updated++
		l.invalidate(serverID)
	}
	return result, nil
}

func bindingSnapshot(binding *ent.AlyraBinding) []predicate.AlyraBinding {
	return []predicate.AlyraBinding{
		entbinding.ID(binding.ID), entbinding.APIURL(binding.APIURL),
		entbinding.ForwardID(binding.ForwardID), entbinding.SessionID(binding.SessionID),
		entbinding.TargetPortManual(binding.TargetPortManual),
	}
}

// Write only the changed fields, in one PATCH after local edits. If the local
// commit fails, undo that PATCH only while Alyra still has the values we wrote.
func (l *Logic) saveWithForward(client *remote.Client, service *remote.Service, port uint16, group *string, save func(repository.Store) error) error {
	var before, patch remote.ServicePatch
	if port != 0 && int(port) != service.TargetPort {
		if service.TargetPort < 1 || service.TargetPort > 65535 {
			return inputError("invalid Alyra target port")
		}
		before.TargetPort, patch.TargetPort = uint16(service.TargetPort), port
	}
	if group != nil {
		name := strings.TrimSpace(*group)
		if len(name) > 255 {
			return inputError("Alyra group name exceeds 255 bytes")
		}
		if name != service.GroupName {
			before.GroupName, patch.GroupName = &service.GroupName, &name
		}
	}
	if patch == (remote.ServicePatch{}) {
		return l.svc.Store.InTx(l.ctx, save)
	}
	applied := false
	err := l.svc.Store.InTx(l.ctx, func(store repository.Store) error {
		if err := save(store); err != nil {
			return err
		}
		if err := client.UpdateService(l.ctx, service.ID, before, patch); err != nil {
			return remoteError(fmt.Errorf("could not confirm update for Alyra forward %s; check it before retrying: %w", service.ID, err))
		}
		applied = true
		return nil
	})
	if err != nil && applied {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 15*time.Second)
		defer cancel()
		if undoErr := client.UpdateService(cleanupCtx, service.ID, patch, before); undoErr != nil {
			return remoteError(fmt.Errorf("node save failed; verify Alyra forward %s: %w", service.ID, undoErr))
		}
	}
	return err
}

func (l *Logic) UpdateNode(data *node.Node, change *types.AlyraBindingUpdate) error {
	action := ""
	if change != nil {
		if err := l.svc.Validate(change); err != nil {
			return inputError(err.Error())
		}
		action = change.Action
		if action == "bind" && (change.ForwardID == "" || change.SessionID == "") {
			return inputError("select an active forwarding session")
		}
	}
	binding, err := l.svc.Store.Ent().AlyraBinding.Query().Where(entbinding.NodeID(data.Id)).Only(l.ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	if binding == nil && action != "bind" && action != "create" {
		if action != "" {
			return inputError("this node is no longer bound; reopen its settings")
		}
		return l.svc.Store.Node().UpdateNode(l.ctx, data)
	}
	if action == "create" {
		if binding != nil || change == nil || change.Create == nil || change.ForwardID != "" || change.SessionID != "" || change.GroupName != nil || change.TargetPortManual != nil || change.TargetPort != nil {
			return inputError("create a new forward only for an unbound node")
		}
		return l.CreateForwardForNode(data, change.Create)
	}
	if action == "unbind" {
		return l.svc.Store.InTx(l.ctx, func(store repository.Store) error {
			count, err := store.Ent().AlyraBinding.Delete().Where(bindingSnapshot(binding)...).Exec(l.ctx)
			if err != nil {
				return err
			}
			if count == 0 {
				return inputError("binding changed while saving; reopen the node and try again")
			}
			return store.Node().UpdateNode(l.ctx, data)
		})
	}

	config, client, err := l.client()
	if err != nil {
		return err
	}
	var forwardID, sessionID string
	if action == "bind" {
		forwardID, sessionID = change.ForwardID, change.SessionID
	} else {
		if binding.APIURL != config.APIURL {
			return inputError("this node is bound to another Alyra API address")
		}
		forwardID, sessionID = binding.ForwardID, binding.SessionID
		if change != nil && ((change.ForwardID != "" && change.ForwardID != forwardID) || (change.SessionID != "" && change.SessionID != sessionID)) {
			return inputError("binding changed while saving; reopen the node and try again")
		}
	}
	manual := binding != nil && binding.APIURL == config.APIURL && binding.ForwardID == forwardID && binding.TargetPortManual
	var group *string
	var requested *uint16
	if change != nil {
		group, requested = change.GroupName, change.TargetPort
		if change.TargetPortManual != nil {
			manual = *change.TargetPortManual
		}
	}
	entry, err := selectSession(l.ctx, client, forwardID, sessionID)
	if err != nil {
		return remoteError(err)
	}
	entryHost, entryPort, err := entry.Endpoint()
	if err != nil {
		return remoteError(err)
	}
	if entry.service.TargetType != remote.TargetTypeNatGateway {
		data.Address = entryHost
	}
	data.Port = entryPort
	manual, port, err := targetPort(l.ctx, l.svc.Store, data, manual, requested)
	if err != nil {
		return err
	}
	return l.saveWithForward(client, entry.service, port, group, func(store repository.Store) error {
		bindings := store.Ent().AlyraBinding
		var err error
		if binding == nil {
			err = bindings.Create().SetNodeID(data.Id).SetAPIURL(config.APIURL).SetForwardID(forwardID).
				SetSessionID(sessionID).SetTargetPortManual(manual).Exec(l.ctx)
		} else {
			update := bindings.UpdateOneID(binding.ID).Where(bindingSnapshot(binding)...).SetTargetPortManual(manual)
			if action == "bind" {
				update.SetAPIURL(config.APIURL).SetForwardID(forwardID).SetSessionID(sessionID)
			}
			err = update.Exec(l.ctx)
		}
		if ent.IsNotFound(err) {
			return inputError("binding changed while saving; reopen the node and try again")
		}
		if ent.IsConstraintError(err) {
			return inputError("this Alyra forward or node is already bound")
		}
		if err != nil {
			return err
		}
		return store.Node().UpdateNode(l.ctx, data)
	})
}

func (l *Logic) CreateForwardForNode(data *node.Node, input *types.CreateAlyraForward) error {
	if input == nil {
		return inputError("provide forwarding details")
	}
	if err := l.svc.Validate(input); err != nil {
		return inputError(err.Error())
	}
	targetHost := strings.TrimSpace(input.TargetHost)
	groupName := strings.TrimSpace(input.GroupName)
	if strings.ContainsAny(targetHost, "/\\ \t\r\n@?#") || (strings.Contains(targetHost, ":") && net.ParseIP(targetHost) == nil) {
		return inputError("invalid Alyra target address")
	}
	if len(groupName) > 255 {
		return inputError("Alyra group name exceeds 255 bytes")
	}
	requested := uint16(input.TargetPort)
	manual, port, err := targetPort(l.ctx, l.svc.Store, data, input.TargetPortManual, &requested)
	if err != nil {
		return err
	}
	config, client, err := l.client()
	if err != nil {
		return err
	}
	service, err := client.Create(l.ctx, remote.CreateService{
		ChainID: input.ChainID, TargetHost: targetHost, TargetPort: int(port),
		Protocol: input.Protocol, Remark: data.Name, GroupName: groupName,
	})
	if err != nil {
		return remoteError(err)
	}
	// The latest Alyra API may lock a chain to one L4 entry group. The create
	// response is not guaranteed to include the enriched chain metadata, so
	// re-read the service before issuing its first session.
	service, err = client.Service(l.ctx, service.ID)
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 15*time.Second)
		defer cancel()
		if cleanupErr := client.Delete(cleanupCtx, service.ID); cleanupErr != nil {
			return remoteError(fmt.Errorf("could not read Alyra forward %s after creation; remove it manually: %s", service.ID, cleanupErr))
		}
		return remoteError(err)
	}
	entryGroupID := input.EntryGroupID
	if service.EntryGroupID != "" {
		entryGroupID = service.EntryGroupID
	}
	cleanup := func(cause error) error {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 15*time.Second)
		defer cancel()
		if cleanupErr := client.Delete(cleanupCtx, service.ID); cleanupErr != nil {
			return remoteError(fmt.Errorf("node update failed; remove Alyra forward %s manually: %s", service.ID, cleanupErr))
		}
		return cause
	}
	session, err := client.Issue(l.ctx, service.ID, remote.IssueSession{
		EntryGroupID: entryGroupID, RequestedPort: input.RequestedPort,
	})
	if err != nil {
		return cleanup(remoteError(err))
	}
	data.Address, data.Port, err = session.Endpoint()
	if err != nil {
		return cleanup(remoteError(err))
	}
	err = l.svc.Store.InTx(l.ctx, func(store repository.Store) error {
		if err := saveBinding(l.ctx, store.Ent(), data.Id, config.APIURL, service.ID, session.SessionID, manual); err != nil {
			return err
		}
		return store.Node().UpdateNode(l.ctx, data)
	})
	if err != nil {
		if ent.IsConstraintError(err) {
			err = inputError("this Alyra forward or node is already bound")
		}
		return cleanup(err)
	}
	l.invalidate(data.ServerId)
	return nil
}

func (l *Logic) CreateNode(data *node.Node, options *types.AlyraNodeOptions) error {
	if options == nil {
		return inputError("missing forwarding options")
	}
	existing := options.ForwardID != "" && options.SessionID != ""
	if (options.Create == nil && !existing) || (options.Create != nil && (options.ForwardID != "" || options.SessionID != "" || options.GroupName != nil || options.TargetPort != nil || options.TargetPortManual)) {
		return inputError("select either an existing forwarding session or create a new forward")
	}
	if err := l.svc.Validate(options); err != nil {
		return inputError(err.Error())
	}
	config, client, err := l.client()
	if err != nil {
		return err
	}
	manual, requested := options.TargetPortManual, options.TargetPort
	if input := options.Create; input != nil {
		if len(strings.TrimSpace(input.GroupName)) > 255 {
			return inputError("Alyra group name exceeds 255 bytes")
		}
		p := uint16(input.TargetPort)
		manual, requested = input.TargetPortManual, &p
	}
	manual, port, err := targetPort(l.ctx, l.svc.Store, data, manual, requested)
	if err != nil {
		return err
	}
	var service *remote.Service
	var session *remote.Session
	if input := options.Create; input != nil {
		service, err = client.Create(l.ctx, remote.CreateService{
			ChainID: input.ChainID, TargetHost: strings.TrimSpace(input.TargetHost), TargetPort: int(port),
			Protocol: input.Protocol, Remark: data.Name, GroupName: strings.TrimSpace(input.GroupName),
		})
		if err != nil {
			return remoteError(err)
		}
		service, err = client.Service(l.ctx, service.ID)
		if err != nil {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 15*time.Second)
			defer cancel()
			if cleanupErr := client.Delete(cleanupCtx, service.ID); cleanupErr != nil {
				return remoteError(fmt.Errorf("could not read Alyra forward %s after creation; remove it manually: %s", service.ID, cleanupErr))
			}
			return remoteError(err)
		}
		port = 0 // The target was already supplied when creating the forward.
		entryGroupID := input.EntryGroupID
		if service.EntryGroupID != "" {
			entryGroupID = service.EntryGroupID
		}
		session, err = client.Issue(l.ctx, service.ID, remote.IssueSession{EntryGroupID: entryGroupID, RequestedPort: input.RequestedPort})
	} else {
		entry, selectErr := selectSession(l.ctx, client, options.ForwardID, options.SessionID)
		if selectErr != nil {
			return remoteError(selectErr)
		}
		service, session = entry.service, entry.Session
	}
	forwardID, created := service.ID, options.Create != nil
	if err == nil {
		var entryPort uint16
		var entryHost string
		entryHost, entryPort, err = session.Endpoint()
		if err == nil {
			if service.TargetType != remote.TargetTypeNatGateway {
				data.Address = entryHost
			}
			data.Port = entryPort
		}
	}
	if err == nil {
		err = l.saveWithForward(client, service, port, options.GroupName, func(store repository.Store) error {
			if err := store.Node().InsertNode(l.ctx, data); err != nil {
				return err
			}
			return saveBinding(l.ctx, store.Ent(), data.Id, config.APIURL, forwardID, session.SessionID, manual)
		})
	}
	if err != nil {
		if created {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 15*time.Second)
			defer cancel()
			if cleanupErr := client.Delete(cleanupCtx, forwardID); cleanupErr != nil {
				return remoteError(fmt.Errorf("node creation failed; remove Alyra forward %s manually: %s", forwardID, cleanupErr))
			}
		}
		if ent.IsConstraintError(err) {
			return inputError("this Alyra forward is already bound to another node")
		}
		return remoteError(err)
	}
	l.invalidate(data.ServerId)
	return nil
}

func (l *Logic) invalidate(serverID int64) {
	if l.svc.Redis == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 10*time.Second)
	defer cancel()
	if err := l.svc.Store.Node().ClearServerCache(ctx, serverID); err != nil {
		zap.S().Warnw("alyra node saved but cache invalidation failed", "server_id", serverID, "error", err)
	}
}
