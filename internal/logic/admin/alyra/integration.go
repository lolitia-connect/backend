package alyra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ariga.io/entcache"
	"github.com/perfect-panel/server/ent"
	entbinding "github.com/perfect-panel/server/ent/alyrabinding"
	entnode "github.com/perfect-panel/server/ent/node"
	"github.com/perfect-panel/server/ent/predicate"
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
	return &Logic{ctx: entcache.Skip(ctx), svc: service}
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
	return &types.AlyraBinding{
		NodeID: b.NodeID, APIURL: b.APIURL, ForwardID: b.ForwardID, SessionID: b.SessionID,
		TargetPortManual: b.TargetPortManual, VerifySvcID: b.VerifySvcID, SvcIDPending: b.SvcIDPending,
	}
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
			ProxyProtocolV2: service.ProxyProtocolV2, IncludeSvcID: service.IncludeSvcID,
			ProxyProtocolReady: service.ProxyProtocolReady, ProxyProtocolSupported: service.ProxyProtocolSupported,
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

func bindingSnapshot(binding *ent.AlyraBinding) []predicate.AlyraBinding {
	return []predicate.AlyraBinding{
		entbinding.ID(binding.ID), entbinding.UpdatedAt(binding.UpdatedAt), entbinding.APIURL(binding.APIURL),
		entbinding.ForwardID(binding.ForwardID), entbinding.SessionID(binding.SessionID),
		entbinding.TargetPortManual(binding.TargetPortManual), entbinding.VerifySvcID(binding.VerifySvcID),
		entbinding.SvcIDPending(binding.SvcIDPending),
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
