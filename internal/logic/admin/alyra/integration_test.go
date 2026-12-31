package alyra

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/ent/enttest"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	remote "github.com/perfect-panel/server/pkg/alyra"
	_ "modernc.org/sqlite"
)

var fixtureID atomic.Uint64

var (
	testAlyraAPIKey        = strings.Repeat("a", 48)
	replacementAlyraAPIKey = strings.Repeat("b", 48)
)

type fixture struct {
	logic        *Logic
	client       *ent.Client
	url          string
	port         int
	targetPort   int
	targetType   string
	groupName    string
	entryGroupID string
	issuedGroup  string
	lastPatch    remote.ServicePatch
	patchStatus  int
	patches      int
	issueFailure bool
	unavailable  bool
	deletes      int

	proxy, include   atomic.Bool
	ready, supported atomic.Bool
	ignoreProxy      atomic.Bool
	proxyWrites      atomic.Int32
	protocol         string
	replacement      *remote.Service
}

func newIntegrationClient(t *testing.T) *ent.Client {
	t.Helper()
	db, err := sql.Open("sqlite", fmt.Sprintf("file:alyra-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", fixtureID.Add(1)))
	if err != nil {
		t.Fatal(err)
	}
	client := enttest.NewClient(t, enttest.WithOptions(ent.Driver(entsql.OpenDB(dialect.SQLite, db))))
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func setupIntegration(t *testing.T) *fixture {
	t.Helper()
	client := newIntegrationClient(t)
	ctx := context.Background()
	client.Node.Create().SetID(1).SetName("existing").SetAddress("old.example.com").SetPort(443).SetServerID(99).SetProtocol("vless").SetProtocolID("2").SetSort(1).SaveX(ctx)
	client.Node.Create().SetID(2).SetName("other").SetSort(2).SaveX(ctx)
	f := &fixture{client: client, port: 2345, targetPort: 443}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testAlyraAPIKey || !strings.HasPrefix(r.URL.Path, "/api/") {
			t.Error("incorrect Alyra API request")
		}
		if f.unavailable {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"API_TOKEN_REQUIRED"}`)
			return
		}
		service := remote.Service{ID: "l4s-1", TargetType: f.targetType, Enabled: true, TargetPort: f.targetPort, GroupName: f.groupName, EntryGroupID: f.entryGroupID,
			Protocol: f.protocol, ProxyProtocolV2: f.proxy.Load(), IncludeSvcID: f.include.Load(), ProxyProtocolReady: f.ready.Load(), ProxyProtocolSupported: f.supported.Load()}
		session := remote.Session{ServiceID: "l4s-1", SessionID: "session-1", NodeHost: "entry.example.com", AllocatedPort: f.port, Status: "active", EntryGroupID: f.entryGroupID}
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/api/user/services/l4s-1":
			f.patches++
			var body struct {
				remote.ServicePatch
				ExpectedProxy   *bool `json:"expectedProxyProtocolV2"`
				ExpectedInclude *bool `json:"expectedIncludeSvcId"`
			}
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&body); err != nil || body.ServicePatch == (remote.ServicePatch{}) {
				t.Errorf("bad forward update: %v / %v", body, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.lastPatch = body.ServicePatch
			if f.patchStatus != 0 {
				w.WriteHeader(f.patchStatus)
				return
			}
			if body.ProxyProtocolV2 != nil || body.IncludeSvcID != nil {
				if body.ExpectedProxy == nil || body.ExpectedInclude == nil || body.ProxyProtocolV2 == nil || body.IncludeSvcID == nil ||
					*body.ExpectedProxy != f.proxy.Load() || *body.ExpectedInclude != f.include.Load() || *body.ProxyProtocolV2 != *body.IncludeSvcID {
					w.WriteHeader(http.StatusConflict)
					return
				}
				if !f.ignoreProxy.Load() {
					f.proxy.Store(*body.ProxyProtocolV2)
					f.include.Store(*body.IncludeSvcID)
				}
				f.proxyWrites.Add(1)
			}
			if body.TargetPort != 0 {
				f.targetPort = int(body.TargetPort)
			}
			if body.GroupName != nil {
				f.groupName = *body.GroupName
			}
			fmt.Fprint(w, `{"ok":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services":
			var input remote.CreateService
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
			}
			if input.ProxyProtocolV2 != nil && input.IncludeSvcID != nil {
				f.proxy.Store(*input.ProxyProtocolV2)
				f.include.Store(*input.IncludeSvcID)
			}
			f.groupName, f.targetPort = input.GroupName, input.TargetPort
			service.GroupName, service.TargetPort = input.GroupName, input.TargetPort
			_ = json.NewEncoder(w).Encode(service)
		case r.Method == http.MethodDelete:
			f.deletes++
			fmt.Fprint(w, `{"ok":true}`)
		case strings.HasSuffix(r.URL.Path, "/services/l4s-1/sessions"):
			var input struct {
				EntryGroupID string `json:"entryGroupId"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
			}
			f.issuedGroup = input.EntryGroupID
			if f.issueFailure {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"PORT_IN_USE"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(session)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services/replacement" && f.replacement != nil:
			_ = json.NewEncoder(w).Encode(f.replacement)
		case strings.HasSuffix(r.URL.Path, "/sessions"):
			sessions := []remote.Session{session}
			if f.replacement != nil {
				session.ServiceID, session.SessionID = f.replacement.ID, "replacement-entry"
				sessions = append(sessions, session)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"rows": sessions})
		case strings.HasSuffix(r.URL.Path, "/services/l4s-1") || r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(service)
		case strings.HasSuffix(r.URL.Path, "/services"):
			_ = json.NewEncoder(w).Encode([]remote.Service{service})
		default:
			fmt.Fprint(w, `[]`)
		}
	}))
	t.Cleanup(server.Close)
	f.url = server.URL
	store := repository.NewStore(client, nil)
	payload, _ := json.Marshal(connection{APIURL: server.URL, APIKey: testAlyraAPIKey})
	if err := store.System().UpsertByCategoryKey(ctx, "alyra", configKey, string(payload), "string", ""); err != nil {
		t.Fatal(err)
	}
	f.logic = NewLogic(ctx, &svc.ServiceContext{Store: store, Ent: client})
	return f
}

func TestAlyraBindingSyncConstraintsAndCascade(t *testing.T) {
	f := setupIntegration(t)
	ctx := context.Background()
	if err := f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	n := f.client.Node.GetX(ctx, 1)
	if n.Address != "entry.example.com" || n.Port != 2345 || n.ServerID != 99 || n.Protocol != "vless" || n.ProtocolID != "2" {
		t.Fatalf("sync changed unrelated node fields: %+v", n)
	}
	if err := f.logic.Bind(&types.BindAlyraRequest{NodeID: 2, ForwardID: "l4s-1", SessionID: "session-1"}); err == nil {
		t.Fatal("duplicate forward binding accepted")
	}
	if f.client.Node.GetX(ctx, 2).Address != "" {
		t.Fatal("failed binding partially updated node")
	}
	if err := f.client.AlyraBinding.Create().SetNodeID(999).SetAPIURL(f.url).SetForwardID("missing").SetSessionID("missing").Exec(ctx); err == nil {
		t.Fatal("foreign key did not reject nonexistent node")
	}
	f.port = 3456
	result, err := f.logic.Sync(&types.SyncAlyraRequest{})
	if err != nil || result.Updated != 1 || len(result.Errors) != 0 || f.client.Node.GetX(ctx, 1).Port != 3456 {
		t.Fatalf("sync failed: %+v %v", result, err)
	}
	f.port = 0
	result, err = f.logic.Sync(&types.SyncAlyraRequest{})
	if err != nil || result.Updated != 0 || len(result.Errors) != 1 || f.client.Node.GetX(ctx, 1).Port != 3456 {
		t.Fatalf("invalid remote endpoint overwrote node: %+v %v", result, err)
	}
	f.unavailable = true
	state, stateErr := f.logic.State()
	if stateErr != nil || state.Error == "" || len(state.Bindings) != 1 {
		t.Fatalf("remote outage hid local bindings: %+v %v", state, stateErr)
	}
	if err := f.client.Node.DeleteOneID(1).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if f.client.AlyraBinding.Query().CountX(ctx) != 0 || f.deletes != 0 {
		t.Fatal("local deletion must only cascade the local binding")
	}
}

func TestAlyraNatGatewayBindingsPreserveNodeAddressAndUpdatePort(t *testing.T) {
	f := setupIntegration(t)
	f.targetType = remote.TargetTypeNatGateway
	ctx := t.Context()

	if err := f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	assertEndpoint := func(wantPort uint16) {
		t.Helper()
		stored := f.client.Node.GetX(ctx, 1)
		if stored.Address != "old.example.com" || stored.Port != wantPort {
			t.Fatalf("NAT binding endpoint = %s:%d, want old.example.com:%d", stored.Address, stored.Port, wantPort)
		}
	}
	assertEndpoint(2345)

	f.port = 3456
	result, err := f.logic.Sync(&types.SyncAlyraRequest{NodeID: 1})
	if err != nil || result.Updated != 1 || len(result.Errors) != 0 {
		t.Fatalf("NAT binding sync failed: %+v %v", result, err)
	}
	assertEndpoint(3456)

	f.seedProtocols(t)
	data, err := f.logic.svc.Store.Node().FindOneNode(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	data.Name = "updated NAT node"
	f.port = 4567
	if err := f.logic.UpdateNode(data, &types.AlyraBindingUpdate{Action: "sync"}); err != nil {
		t.Fatal(err)
	}
	assertEndpoint(4567)
	if stored := f.client.Node.GetX(ctx, 1); stored.Name != "updated NAT node" {
		t.Fatalf("node metadata was not saved: %+v", stored)
	}
}

func TestAlyraNatGatewayCreateNodePreservesSuppliedAddress(t *testing.T) {
	f := setupIntegration(t)
	f.targetType = remote.TargetTypeNatGateway
	f.seedProtocols(t)
	data := &node.Node{
		Name: "NAT node", Address: "gateway.example.test", NodeType: "landing",
		ServerId: 99, Protocol: "vless", ProtocolId: "2",
	}
	options := &types.AlyraNodeOptions{ForwardID: "l4s-1", SessionID: "session-1"}
	if err := f.logic.CreateNode(data, options); err != nil {
		t.Fatal(err)
	}
	stored := f.client.Node.GetX(t.Context(), data.Id)
	if stored.Address != "gateway.example.test" || stored.Port != 2345 {
		t.Fatalf("created NAT node endpoint = %s:%d", stored.Address, stored.Port)
	}
}

func newForwardOptions() *types.AlyraNodeOptions {
	return &types.AlyraNodeOptions{Create: &types.CreateAlyraForward{ChainID: "chain-1", EntryGroupID: "group-1", TargetHost: "target.example.com", TargetPort: 443, Protocol: "tcp_udp"}}
}

func TestAlyraCreateRollsBackRemoteAndLocalFailures(t *testing.T) {
	f := setupIntegration(t)
	ctx := context.Background()
	f.issueFailure = true
	if err := f.logic.CreateNode(&node.Node{Name: "new"}, newForwardOptions()); err == nil {
		t.Fatal("failed allocation accepted")
	}
	if f.deletes != 1 || f.client.Node.Query().CountX(ctx) != 2 {
		t.Fatal("failed allocation left remote service or local node")
	}
	f.issueFailure = false
	if err := f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	if err := f.logic.CreateNode(&node.Node{Name: "new"}, newForwardOptions()); err == nil {
		t.Fatal("binding constraint ignored")
	}
	if f.deletes != 2 || f.client.Node.Query().CountX(ctx) != 2 {
		t.Fatal("failed binding did not roll back node and created service")
	}
	if err := f.logic.Unbind(&types.UnbindAlyraRequest{NodeID: 1}); err != nil {
		t.Fatal(err)
	}
	data := &node.Node{Name: "new", Protocol: "vless"}
	if err := f.logic.CreateNode(data, newForwardOptions()); err != nil {
		t.Fatal(err)
	}
	if data.Id == 0 || f.client.Node.GetX(ctx, data.Id).Port != 2345 || f.client.AlyraBinding.Query().CountX(ctx) != 1 {
		t.Fatal("successful create did not persist node and binding")
	}
}

func TestAdoptingAnExistingSessionKeepsTheRemoteForwardOnFailure(t *testing.T) {
	f := setupIntegration(t)
	ctx := t.Context()
	group, port := "Voice", uint16(8443)
	options := &types.AlyraNodeOptions{ForwardID: "l4s-1", SessionID: "session-1", GroupName: &group, TargetPortManual: true, TargetPort: &port}
	insertBlocked := true
	f.client.Node.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if insertBlocked && m.Op().Is(ent.OpCreate) {
				return nil, fmt.Errorf("node catalog is read-only")
			}
			return next.Mutate(ctx, m)
		})
	})
	for _, attempt := range []struct {
		options *types.AlyraNodeOptions
		reason  string
	}{
		{&types.AlyraNodeOptions{Create: newForwardOptions().Create, ForwardID: options.ForwardID}, "select either"},
		{&types.AlyraNodeOptions{ForwardID: options.ForwardID, SessionID: "retired"}, "session no longer exists"},
		{options, "node catalog is read-only"},
	} {
		if err := f.logic.CreateNode(&node.Node{Name: "Adopted"}, attempt.options); err == nil || !strings.Contains(err.Error(), attempt.reason) {
			t.Fatalf("creating node returned %v, want %q", err, attempt.reason)
		}
		if f.client.Node.Query().CountX(ctx) != 2 || f.client.AlyraBinding.Query().CountX(ctx) != 0 || f.deletes != 0 || f.patches != 0 {
			t.Fatal("failed adoption changed the node catalog or upstream forward")
		}
	}
	insertBlocked = false
	adopted := &node.Node{Name: "Adopted", Protocol: "vless"}
	if err := f.logic.CreateNode(adopted, options); err != nil {
		t.Fatal(err)
	}
	if f.groupName != group || f.targetPort != int(port) || f.patches != 1 {
		t.Fatal("adoption did not update group and target in one request")
	}
	binding := f.client.AlyraBinding.Query().OnlyX(ctx)
	stored := f.client.Node.GetX(ctx, adopted.Id)
	if stored.Address != "entry.example.com" || stored.Port != uint16(f.port) || binding.NodeID != stored.ID || binding.SessionID != options.SessionID || !binding.TargetPortManual || f.deletes != 0 {
		t.Fatalf("adopted node=%+v binding=%+v deletions=%d", stored, binding, f.deletes)
	}
}

func TestAlyraSavePatchesGroupAndPortTogetherAndKeepsLiveValues(t *testing.T) {
	f := setupIntegration(t)
	f.seedProtocols(t)
	ctx := t.Context()
	data, err := f.logic.svc.Store.Node().FindOneNode(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.logic.UpdateNode(data, &types.AlyraBindingUpdate{Action: "bind", ForwardID: "l4s-1", SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	manual, port, name := true, uint16(7000), "  游戏  "
	edit := &types.AlyraBindingUpdate{Action: "sync", ForwardID: "l4s-1", TargetPortManual: &manual, TargetPort: &port, GroupName: &name}
	data.Name, f.port, f.patchStatus = "edited", 3456, http.StatusConflict
	if err := f.logic.UpdateNode(data, edit); err == nil || f.client.AlyraBinding.Query().OnlyX(ctx).TargetPortManual || f.client.Node.GetX(ctx, 1).Name != "existing" {
		t.Fatalf("failed PATCH changed local node or binding: %v", err)
	}
	f.patchStatus = 0
	if err := f.logic.UpdateNode(data, edit); err != nil || f.targetPort != 7000 || f.groupName != "游戏" || f.patches != 2 {
		t.Fatalf("combined update: %d %q %d %v", f.targetPort, f.groupName, f.patches, err)
	}
	if err := f.logic.UpdateNode(data, edit); err != nil || f.patches != 2 {
		t.Fatalf("unchanged save sent a PATCH: %v", err)
	}
	f.targetPort, f.groupName, f.port = 7001, "Live", 4567
	if err := f.logic.UpdateNode(data, nil); err != nil || f.patches != 2 || f.client.Node.GetX(ctx, 1).Port != 4567 || !f.client.AlyraBinding.Query().OnlyX(ctx).TargetPortManual {
		t.Fatalf("manual mode did not keep the remote port and refresh the entry: %v", err)
	}
	name = ""
	if err := f.logic.UpdateNode(data, &types.AlyraBindingUpdate{Action: "sync", GroupName: &name}); err != nil || f.groupName != "" || f.lastPatch.TargetPort != 0 || f.targetPort != 7001 {
		t.Fatalf("clearing the group affected the target: %v", err)
	}
	manual = false
	if err := f.logic.UpdateNode(data, &types.AlyraBindingUpdate{Action: "sync", TargetPortManual: &manual}); err != nil || f.targetPort != 443 || f.lastPatch.GroupName != nil {
		t.Fatalf("returning to automatic mode failed: %v", err)
	}
	f.unavailable = true
	data.Name = "must not persist"
	if err := f.logic.UpdateNode(data, nil); err == nil || f.client.Node.GetX(ctx, 1).Name != "edited" {
		t.Fatal("accepted a save without live Alyra data")
	}
}

func TestUnboundNodeCreatesForwardOnSaveAndRollsBackFailures(t *testing.T) {
	f := setupIntegration(t)
	f.seedProtocols(t)
	ctx := t.Context()
	data, err := f.logic.svc.Store.Node().FindOneNode(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	input := newForwardOptions().Create
	input.GroupName = "  Games  "
	data.Name = "new binding"
	create := &types.AlyraBindingUpdate{Action: "create", Create: input}
	f.issueFailure = true
	if err := f.logic.UpdateNode(data, create); err == nil || f.deletes != 1 || f.client.AlyraBinding.Query().CountX(ctx) != 0 || f.client.Node.GetX(ctx, 1).Name != "existing" {
		t.Fatalf("failed create changed node or left remote service: %v", err)
	}
	f.issueFailure = false
	if err := f.logic.UpdateNode(data, create); err != nil {
		t.Fatal(err)
	}
	entry, err := f.logic.NodeEntry(1)
	if err != nil || entry.Binding == nil || entry.Binding.ForwardID != "l4s-1" || entry.Binding.SessionID != "session-1" || entry.Binding.TargetPortManual || entry.Port != 2345 || entry.Address != "entry.example.com" || f.groupName != "Games" || f.targetPort != 443 {
		t.Fatalf("new forwarding entry missing: %+v %v", entry, err)
	}
	if err := f.logic.UpdateNode(data, create); err == nil || f.deletes != 1 {
		t.Fatal("existing binding was replaced by a second creation")
	}
}

func TestAlyraCreateUsesRemoteConfiguredEntryGroup(t *testing.T) {
	f := setupIntegration(t)
	f.seedProtocols(t)
	f.entryGroupID = "fixed-group"
	data := &node.Node{Name: "new", NodeType: "landing", ServerId: 99, Protocol: "vless", ProtocolId: "2"}
	if err := f.logic.CreateNode(data, newForwardOptions()); err != nil {
		t.Fatal(err)
	}
	if f.issuedGroup != "fixed-group" {
		t.Fatalf("created forward used requested entry group %q instead of Alyra group %q", f.issuedGroup, f.entryGroupID)
	}
}

func TestAlyraNodeSaveBindingChanges(t *testing.T) {
	f := setupIntegration(t)
	ctx := t.Context()
	bind := &types.AlyraBindingUpdate{Action: "bind", ForwardID: "l4s-1", SessionID: "session-1"}
	unbind := &types.AlyraBindingUpdate{Action: "unbind"}
	nodeStore := f.logic.svc.Store.Node()
	data, err := nodeStore.FindOneNode(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	data.Name = "bound on save"
	f.seedProtocols(t)
	if err := f.logic.UpdateNode(data, bind); err != nil {
		t.Fatal(err)
	}
	entry, err := f.logic.NodeEntry(1)
	if err != nil || entry.Binding == nil || entry.Binding.TargetPortManual || entry.Port != 2345 || f.client.Node.GetX(ctx, 1).Name != data.Name {
		t.Fatalf("bind and save: %+v %v", entry, err)
	}

	other, err := nodeStore.FindOneNode(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	other.Name = "must not persist"
	if err := f.logic.UpdateNode(other, bind); err == nil || f.client.Node.GetX(ctx, 2).Name != "other" {
		t.Fatalf("duplicate binding partially saved the node: %v", err)
	}

	f.port = 3456
	data.Name = "synced on save"
	if err := f.logic.UpdateNode(data, &types.AlyraBindingUpdate{Action: "sync"}); err != nil {
		t.Fatal(err)
	}
	entry, err = f.logic.NodeEntry(1)
	if err != nil || entry.Binding == nil || entry.Binding.TargetPortManual || entry.Port != 3456 || f.client.Node.GetX(ctx, 1).Name != data.Name {
		t.Fatalf("sync once and save: %+v %v", entry, err)
	}

	f.unavailable = true
	data.Name = "unbound on save"
	data.Address = "manual.example.test"
	if err := f.logic.UpdateNode(data, unbind); err != nil {
		t.Fatal(err)
	}
	entry, err = f.logic.NodeEntry(1)
	if err != nil || entry.Binding != nil || entry.Address != data.Address || f.client.Node.GetX(ctx, 1).Name != data.Name || f.deletes != 0 {
		t.Fatalf("offline unbind and save: %+v %v", entry, err)
	}
}

func (f *fixture) seedProtocols(t *testing.T) {
	t.Helper()
	f.client.Server.Create().SetID(99).SetProtocols(`[{"type":"trojan","id":"2","port":9443,"enable":true},{"type":"vless","id":"2","port":443,"enable":true},{"type":"vless","id":"3","port":8443,"enable":true}]`).SaveX(t.Context())
}

func TestAlyraProtocolSwitchUsesInstancePortNotEntryPort(t *testing.T) {
	f := setupIntegration(t)
	f.seedProtocols(t)
	ctx := t.Context()
	if err := f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	edit, err := f.logic.svc.Store.Node().FindOneNode(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	edit.ProtocolId, edit.Name = "3", "changed"
	f.patchStatus = http.StatusConflict
	if err := f.logic.UpdateNode(edit, nil); err == nil {
		t.Fatal("failed target update accepted")
	}
	if n := f.client.Node.GetX(ctx, 1); n.ProtocolID != "2" || n.Name == "changed" || f.targetPort != 443 {
		t.Fatal("failed patch partially saved the edit")
	}
	f.patchStatus = 0
	if err := f.logic.UpdateNode(edit, nil); err != nil {
		t.Fatal(err)
	}
	if n := f.client.Node.GetX(ctx, 1); n.ProtocolID != "3" || n.Port != uint16(f.port) || f.targetPort != 8443 {
		t.Fatalf("wrong entry or target: %d/%d", n.Port, f.targetPort)
	}
	f.targetPort = 9443
	if err := f.logic.UpdateNode(edit, nil); err != nil || f.targetPort != 8443 || f.patches != 3 {
		t.Fatalf("unchanged protocol did not reconcile remote target drift: %v", err)
	}
	f.client.Server.UpdateOneID(99).SetProtocols(`[{"type":"vless","id":"3","port":8543,"enable":true}]`).ExecX(ctx)
	if err := f.logic.UpdateNode(edit, nil); err != nil || f.targetPort != 8543 || f.patches != 4 {
		t.Fatalf("same protocol ID did not pick up the new listener port: %v", err)
	}
}

func TestAlyraCreateGroupAndPreserveExplicitManualMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		manual bool
		want   int
	}{
		{"auto", false, 9443}, {"manual equal to protocol", true, 443},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupIntegration(t)
			f.seedProtocols(t)
			data := &node.Node{Name: "new", NodeType: "landing", ServerId: 99, Protocol: "vless", ProtocolId: "2"}
			opts := newForwardOptions()
			opts.Create.TargetPortManual = tc.manual
			opts.Create.GroupName = "  Games "
			if err := f.logic.CreateNode(data, opts); err != nil {
				t.Fatal(err)
			}
			if f.groupName != "Games" || f.patches != 0 || f.client.AlyraBinding.Query().OnlyX(t.Context()).TargetPortManual != tc.manual {
				t.Fatal("group or target mode missing on creation")
			}
			data.Protocol = "trojan"
			if err := f.logic.UpdateNode(data, nil); err != nil {
				t.Fatal(err)
			}
			if f.targetPort != tc.want || f.client.Node.GetX(t.Context(), data.Id).Protocol != "trojan" {
				t.Fatalf("expected target %d, got %d", tc.want, f.targetPort)
			}
		})
	}
}

func TestAlyraLoadsLegacyNekoproxyConnection(t *testing.T) {
	client := newIntegrationClient(t)
	store := repository.NewStore(client, nil)
	legacyKey := "nkp_" + strings.Repeat("c", 48)
	payload, err := json.Marshal(map[string]string{"api_url": "https://alyra.example.test", "api_token": legacyKey})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.System().UpsertByCategoryKey(t.Context(), "nekoproxy", "NekoproxyConnection", string(payload), "string", ""); err != nil {
		t.Fatal(err)
	}
	logic := NewLogic(t.Context(), &svc.ServiceContext{Store: store, Ent: client})
	config, remoteClient, err := logic.client()
	if err != nil || config.APIKey != legacyKey || remoteClient == nil {
		t.Fatalf("legacy connection was not loaded: %+v %v", config, err)
	}
	publicConfig, err := logic.Config()
	if err != nil || !publicConfig.HasAPIKey {
		t.Fatalf("legacy key was not reported as configured: %+v %v", publicConfig, err)
	}
}

func TestAlyraDeleteForwardForNodeRemovesRemoteServiceBeforeNodeDelete(t *testing.T) {
	f := setupIntegration(t)
	if err := f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	if err := f.logic.DeleteForwardForNode(1); err != nil {
		t.Fatal(err)
	}
	if f.deletes != 1 || f.client.AlyraBinding.Query().CountX(t.Context()) != 1 {
		t.Fatalf("remote cleanup did not run without deleting the local binding: deletes=%d bindings=%d", f.deletes, f.client.AlyraBinding.Query().CountX(t.Context()))
	}

	f = setupIntegration(t)
	if err := f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	f.unavailable = true
	if err := f.logic.DeleteForwardForNode(1); err == nil {
		t.Fatal("remote failure was ignored")
	}
	if f.deletes != 0 || f.client.AlyraBinding.Query().CountX(t.Context()) != 1 {
		t.Fatal("remote failure should preserve the local binding")
	}
}

func TestAlyraDeleteForwardRejectsBoundServices(t *testing.T) {
	f := setupIntegration(t)
	if err := f.logic.DeleteForward(&types.DeleteAlyraForwardRequest{ForwardID: "l4s-1"}); err != nil {
		t.Fatal(err)
	}
	if f.deletes != 1 {
		t.Fatalf("unbound forward was not deleted: %d", f.deletes)
	}
	if err := f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	if err := f.logic.DeleteForward(&types.DeleteAlyraForwardRequest{ForwardID: "l4s-1"}); err == nil || f.deletes != 1 {
		t.Fatalf("bound forward was deleted: err=%v deletes=%d", err, f.deletes)
	}
	if err := f.logic.DeleteForward(&types.DeleteAlyraForwardRequest{ForwardID: "bad id"}); err == nil {
		t.Fatal("invalid forward ID was accepted")
	}
}

func TestAlyraConfigMasksAPIKeyAndSeparatesServers(t *testing.T) {
	f := setupIntegration(t)
	config, err := f.logic.Config()
	if err != nil || !config.HasAPIKey {
		t.Fatalf("config: %+v %v", config, err)
	}
	encoded, _ := json.Marshal(config)
	if strings.Contains(string(encoded), testAlyraAPIKey) {
		t.Fatal("config exposed the API key")
	}
	if err := f.logic.UpdateConfig(&types.UpdateAlyraConfigRequest{APIURL: f.url}); err != nil {
		t.Fatal(err)
	}
	if err := f.logic.UpdateConfig(&types.UpdateAlyraConfigRequest{APIURL: "https://other.example.com"}); err == nil {
		t.Fatal("saved API key reused with another server")
	}
	f.client.AlyraBinding.Create().SetNodeID(1).SetAPIURL("https://other.example.com").SetForwardID("l4s-1").SetSessionID("session-1").SaveX(context.Background())
	result, err := f.logic.Sync(&types.SyncAlyraRequest{})
	if err != nil || result.Updated != 0 || f.client.Node.GetX(context.Background(), 1).Address != "old.example.com" {
		t.Fatal("another server's binding was synchronized")
	}
}
