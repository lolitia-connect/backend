package alyra

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/perfect-panel/server/internal/logic/alyraack"
	"github.com/perfect-panel/server/internal/logic/server"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/types"
	remote "github.com/perfect-panel/server/pkg/alyra"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func managedFixture(t *testing.T) *fixture {
	t.Helper()
	f := setupIntegration(t)
	f.seedProtocols(t)
	f.supported.Store(true)
	f.protocol = "tcp_udp"
	cache := miniredis.RunT(t)
	rds := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	t.Cleanup(func() { _ = rds.Close() })
	f.logic.svc.Redis = rds
	f.logic.svc.Store = repository.NewStore(f.client, rds)
	require.NoError(t, alyraack.Record(t.Context(), rds, 99, "vless", "2", nil, ""))
	return f
}

func (f *fixture) acknowledge(t *testing.T, nodeID int64) string {
	t.Helper()
	s := f.logic.svc
	revision, err := server.AlyraPolicyRevision(t.Context(), s, 99, "vless", "2")
	require.NoError(t, err)
	require.NotEmpty(t, revision)
	require.NoError(t, alyraack.Record(t.Context(), s.Redis, 99, "vless", "2", map[string]string{"l4s-1": strconv.FormatInt(nodeID, 10)}, revision))
	return revision
}

func (f *fixture) awaitSync(t *testing.T, nodeID int64, enabled bool) {
	t.Helper()
	require.Eventually(t, func() bool {
		b, err := f.logic.binding(nodeID)
		return err == nil && b != nil && !b.SvcIDPending && b.VerifySvcID == enabled
	}, 5*time.Second, 20*time.Millisecond)
}

func TestVerificationWaitsForExactReceiverAndSenderAcknowledgments(t *testing.T) {
	f := managedFixture(t)
	ctx := t.Context()
	f.client.Node.UpdateOneID(2).SetServerID(99).SetProtocol("vless").SetProtocolID("2").ExecX(ctx)
	other := f.client.AlyraBinding.Create().SetAPIURL(f.url).SetForwardID("other").SetSessionID("entry-2").SetNodeID(2).SaveX(ctx)
	on, off := true, false
	require.NoError(t, f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1", VerifySvcID: &on}))
	entry, err := f.logic.NodeEntry(1)
	require.NoError(t, err)
	require.True(t, entry.Binding.VerifySvcID && entry.Binding.SvcIDPending)
	generation, err := node.ServerCacheGeneration(ctx, f.logic.svc.Redis, 99)
	require.NoError(t, err)
	require.NotEqual(t, "0", generation)
	require.NoError(t, alyraack.Record(ctx, f.logic.svc.Redis, 99, "vless", "2", map[string]string{"l4s-1": "1"}, "stale"))
	response, err := f.logic.Sync(&types.SyncAlyraRequest{NodeID: 1})
	require.NoError(t, err)
	require.Len(t, response.Errors, 1)
	require.Zero(t, f.proxyWrites.Load(), "a stale ACK must not authorize a sender PATCH")
	f.acknowledge(t, 1)
	require.Eventually(t, func() bool { return f.proxy.Load() && f.include.Load() }, 3*time.Second, 10*time.Millisecond)
	entry, err = f.logic.NodeEntry(1)
	require.NoError(t, err)
	require.True(t, entry.Binding.SvcIDPending, "the sender has not applied its snapshot yet")
	f.ready.Store(true)
	f.awaitSync(t, 1, true)
	require.EqualValues(t, 1, f.proxyWrites.Load())
	f.acknowledge(t, 1)
	data, err := f.logic.svc.Store.Node().FindOneNode(ctx, 1)
	require.NoError(t, err)
	require.NoError(t, f.logic.UpdateNode(data, &types.AlyraBindingUpdate{Action: "sync", VerifySvcID: &off}))
	response, err = f.logic.Sync(&types.SyncAlyraRequest{NodeID: 1})
	require.NoError(t, err)
	require.Len(t, response.Errors, 1, "the old active revision is not a pause ACK")
	require.EqualValues(t, 1, f.proxyWrites.Load())
	f.ignoreProxy.Store(true)
	f.acknowledge(t, 1)
	response, err = f.logic.Sync(&types.SyncAlyraRequest{NodeID: 1})
	require.NoError(t, err)
	require.Len(t, response.Errors, 1, "an ignored PATCH must fail readback")
	entry, err = f.logic.NodeEntry(1)
	require.NoError(t, err)
	require.True(t, entry.Binding.SvcIDPending && !entry.Binding.VerifySvcID)
	f.ignoreProxy.Store(false)
	response, err = f.logic.Sync(&types.SyncAlyraRequest{NodeID: 1})
	require.NoError(t, err)
	require.Empty(t, response.Errors)
	f.awaitSync(t, 1, false)
	require.False(t, f.proxy.Load() || f.include.Load())
	require.Equal(t, other.UpdatedAt, f.client.AlyraBinding.GetX(ctx, other.ID).UpdatedAt)
}

func TestVerificationCapabilitiesTargetAndOmission(t *testing.T) {
	on := true
	req := &types.BindAlyraRequest{NodeID: 1, ForwardID: "l4s-1", SessionID: "session-1", VerifySvcID: &on}
	f := setupIntegration(t)
	f.seedProtocols(t)
	f.protocol = "tcp"
	f.supported.Store(true)
	require.ErrorContains(t, f.logic.Bind(req), "ppnode")
	f = managedFixture(t)
	f.supported.Store(false)
	require.ErrorContains(t, f.logic.Bind(req), "does not support")
	f.supported.Store(true)
	f.protocol = "udp"
	require.ErrorContains(t, f.logic.Bind(req), "transport")
	f.protocol = "tcp"
	f.targetPort = 444
	require.ErrorContains(t, f.logic.Bind(req), "port")
	f.targetPort = 443
	f.client.Node.UpdateOneID(1).SetNodeType("front").ExecX(t.Context())
	require.ErrorContains(t, f.logic.Bind(req), "inbound")
	require.Zero(t, f.client.AlyraBinding.Query().CountX(t.Context()))
	_, err := f.logic.Sync(&types.SyncAlyraRequest{VerifySvcID: &on})
	require.Error(t, err, "bulk sync must not toggle every linked sender")
	f.proxy.Store(true)
	req.VerifySvcID = nil
	require.NoError(t, f.logic.Bind(req))
	resp, err := f.logic.Sync(&types.SyncAlyraRequest{})
	require.NoError(t, err)
	require.Equal(t, 1, resp.Updated)
	require.True(t, f.proxy.Load() && !f.include.Load())
	require.Zero(t, f.proxyWrites.Load())
	entry, err := f.logic.NodeEntry(1)
	require.NoError(t, err)
	encoded, err := json.Marshal(entry.Binding)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"verify_svc_id":false`)
}

func TestEnableNodeWhileEditedBindingAwaitsReceiver(t *testing.T) {
	f := managedFixture(t)
	ctx := t.Context()
	f.ready.Store(true)
	f.client.Node.UpdateOneID(1).SetEnabled(false).ExecX(ctx)
	n, err := f.logic.svc.Store.Node().FindOneNode(ctx, 1)
	require.NoError(t, err)
	on := true
	require.NoError(t, f.logic.UpdateNode(n, &types.AlyraBindingUpdate{
		Action: "bind", ForwardID: "l4s-1", SessionID: "session-1", VerifySvcID: &on,
	}))
	disabledRevision, err := server.AlyraPolicyRevision(ctx, f.logic.svc, 99, "vless", "2")
	require.NoError(t, err)
	require.NotEmpty(t, disabledRevision)
	before, err := f.logic.binding(1)
	require.NoError(t, err)
	require.True(t, before.SvcIDPending)

	n.Enabled = &on
	f.supported.Store(false)
	require.ErrorContains(t, f.logic.SetEnabled(n), "does not support")
	require.False(t, f.client.Node.GetX(ctx, 1).Enabled)
	f.supported.Store(true)
	require.NoError(t, f.logic.SetEnabled(n))
	require.True(t, f.client.Node.GetX(ctx, 1).Enabled)
	after, err := f.logic.binding(1)
	require.NoError(t, err)
	require.True(t, after.UpdatedAt.After(before.UpdatedAt), "the disabled node's retry must be superseded")
	require.NoError(t, f.logic.SetEnabled(n), "repeating a committed enable must not report a failed update")
	require.NoError(t, alyraack.Record(ctx, f.logic.svc.Redis, 99, "vless", "2", nil, disabledRevision))
	require.Never(t, func() bool { return f.proxyWrites.Load() != 0 }, 350*time.Millisecond, 20*time.Millisecond)
	b, err := f.logic.binding(1)
	require.NoError(t, err)
	require.True(t, b.SvcIDPending)
	require.NotEqual(t, disabledRevision, f.acknowledge(t, 1))
	f.awaitSync(t, 1, true)
	require.EqualValues(t, 1, f.proxyWrites.Load())
}

func TestVerifiedNodeMovesToSharedListener(t *testing.T) {
	f := managedFixture(t)
	ctx := t.Context()
	f.proxy.Store(true)
	f.include.Store(true)
	f.ready.Store(true)
	f.client.AlyraBinding.Create().SetNodeID(1).SetAPIURL(f.url).SetForwardID("l4s-1").SetSessionID("session-1").SetVerifySvcID(true).SaveX(ctx)
	f.client.Node.UpdateOneID(2).SetServerID(99).SetProtocol("vless").SetProtocolID("3").ExecX(ctx)
	other := f.client.AlyraBinding.Create().SetNodeID(2).SetAPIURL(f.url).SetForwardID("l4s-other").SetSessionID("other-entry").SetVerifySvcID(true).SaveX(ctx)
	oldRevision := f.acknowledge(t, 1)
	cache := f.logic.svc.Redis
	services := map[string]string{"l4s-1": "1", "l4s-other": "2"}
	require.NoError(t, alyraack.Record(ctx, cache, 99, "vless", "3", services, oldRevision))
	data, err := f.logic.svc.Store.Node().FindOneNode(ctx, 1)
	require.NoError(t, err)
	data.ProtocolId = "3"
	require.NoError(t, f.logic.UpdateNode(data, nil))
	stored := f.client.Node.GetX(ctx, 1)
	require.Equal(t, "3", stored.ProtocolID)
	require.EqualValues(t, f.port, stored.Port, "public entry port must not become the listener port")
	binding, err := f.logic.binding(1)
	require.NoError(t, err)
	require.True(t, binding.VerifySvcID && binding.SvcIDPending)
	old, err := server.AlyraPolicyRevision(ctx, f.logic.svc, 99, "vless", "2")
	require.NoError(t, err)
	require.Empty(t, old)
	paused, err := server.AlyraPolicyRevision(ctx, f.logic.svc, 99, "vless", "3")
	require.NoError(t, err)
	require.NotEqual(t, oldRevision, paused)
	require.Never(t, func() bool { return f.proxyWrites.Load() != 0 }, 350*time.Millisecond, 20*time.Millisecond)
	require.Equal(t, 443, f.targetPort, "must wait for the new listener's pause ACK")
	f.ready.Store(false)
	require.NoError(t, alyraack.Record(ctx, cache, 99, "vless", "3", services, paused))
	require.Eventually(t, func() bool { return f.proxyWrites.Load() == 1 }, 3*time.Second, 10*time.Millisecond)
	binding, err = f.logic.binding(1)
	require.NoError(t, err)
	require.True(t, binding.SvcIDPending, "the old sender readiness must not activate the new port")
	f.ready.Store(true)
	f.awaitSync(t, 1, true)
	require.Equal(t, 8443, f.targetPort)
	require.True(t, f.proxy.Load() && f.include.Load())
	require.EqualValues(t, 1, f.proxyWrites.Load())
	require.Equal(t, other.UpdatedAt, f.client.AlyraBinding.GetX(ctx, other.ID).UpdatedAt)
}

func TestVerifiedPortChangeRetryUsesSavedListener(t *testing.T) {
	f := managedFixture(t)
	ctx := t.Context()
	f.ready.Store(true)
	b := f.client.AlyraBinding.Create().SetNodeID(1).SetAPIURL(f.url).SetForwardID("l4s-1").SetSessionID("session-1").SetVerifySvcID(true).SetSvcIDPending(true).SaveX(ctx)
	f.targetPort = 8443
	f.acknowledge(t, 1)
	f.patchStatus = 409
	res, err := f.logic.Sync(&types.SyncAlyraRequest{NodeID: 1})
	require.NoError(t, err)
	require.Len(t, res.Errors, 1)
	require.True(t, f.client.AlyraBinding.GetX(ctx, b.ID).SvcIDPending)
	f.patchStatus = 0
	res, err = f.logic.Sync(&types.SyncAlyraRequest{NodeID: 1})
	require.NoError(t, err)
	require.Empty(t, res.Errors)
	require.Equal(t, 443, f.targetPort)
	require.True(t, f.proxy.Load() && f.include.Load())
	require.False(t, f.client.AlyraBinding.GetX(ctx, b.ID).SvcIDPending)
}

func TestVerifiedManualPortMustMatchSelectedListener(t *testing.T) {
	f := managedFixture(t)
	data, err := f.logic.svc.Store.Node().FindOneNode(t.Context(), 1)
	require.NoError(t, err)
	manual, verify, wrong := true, true, uint16(8443)
	err = f.logic.UpdateNode(data, &types.AlyraBindingUpdate{Action: "bind", ForwardID: "l4s-1", SessionID: "session-1", TargetPortManual: &manual, TargetPort: &wrong, VerifySvcID: &verify})
	require.ErrorContains(t, err, "443")
	require.Zero(t, f.patches)
	require.Zero(t, f.client.AlyraBinding.Query().CountX(t.Context()))
}

func TestVerifiedRebindMaintainsProtectionAndReleasesOnlyPreviousSender(t *testing.T) {
	f := managedFixture(t)
	ctx := t.Context()
	f.proxy.Store(true)
	f.include.Store(true)
	f.ready.Store(true)
	f.replacement = &remote.Service{ID: "replacement", Enabled: true, TargetPort: 443, Protocol: "tcp", ProxyProtocolV2: true, IncludeSvcID: true, ProxyProtocolReady: true, ProxyProtocolSupported: true}
	f.client.AlyraBinding.Create().SetNodeID(1).SetAPIURL(f.url).SetForwardID("l4s-1").SetSessionID("session-1").SetVerifySvcID(true).SetSvcIDPending(true).SaveX(ctx)
	previousRevision := f.acknowledge(t, 1)
	require.NoError(t, f.logic.Bind(&types.BindAlyraRequest{NodeID: 1, ForwardID: "replacement", SessionID: "replacement-entry"}))
	b := f.client.AlyraBinding.Query().OnlyX(ctx)
	require.True(t, b.SvcIDPending && b.VerifySvcID)
	require.Equal(t, "replacement", b.ForwardID)
	require.False(t, f.proxy.Load() || f.include.Load())
	require.EqualValues(t, 1, f.proxyWrites.Load())
	revision, err := server.AlyraPolicyRevision(ctx, f.logic.svc, 99, "vless", "2")
	require.NoError(t, err)
	require.NotEqual(t, previousRevision, revision)
	require.NoError(t, alyraack.Record(ctx, f.logic.svc.Redis, 99, "vless", "2", map[string]string{"replacement": "1"}, revision))
	f.awaitSync(t, 1, true)
}

func TestVerifiedDetachNeverFallsBackOnFailure(t *testing.T) {
	for _, operation := range []string{"unbind", "delete"} {
		t.Run(operation, func(t *testing.T) {
			f := managedFixture(t)
			ctx := t.Context()
			f.proxy.Store(true)
			f.include.Store(true)
			f.ready.Store(true)
			f.client.AlyraBinding.Create().SetNodeID(1).SetAPIURL(f.url).SetForwardID("l4s-1").SetSessionID("session-1").SetVerifySvcID(true).SaveX(ctx)
			f.acknowledge(t, 1)
			detach := func() error {
				if operation == "delete" {
					return f.logic.DeleteNode(1)
				}
				return f.logic.Unbind(&types.UnbindAlyraRequest{NodeID: 1})
			}
			f.unavailable = true
			done := make(chan error, 1)
			go func() { done <- detach() }()
			require.Eventually(t, func() bool {
				b, err := f.logic.binding(1)
				return err == nil && b != nil && b.SvcIDPending
			}, time.Second, 10*time.Millisecond)
			f.acknowledge(t, 1)
			require.Error(t, <-done)
			b := f.client.AlyraBinding.Query().OnlyX(ctx)
			require.True(t, b.SvcIDPending && b.VerifySvcID)
			require.Zero(t, f.deletes)
			f.unavailable = false
			require.NoError(t, detach())
			require.Zero(t, f.client.AlyraBinding.Query().CountX(ctx))
			if operation == "delete" {
				require.Equal(t, 1, f.deletes)
				require.Equal(t, 1, f.client.Node.Query().CountX(ctx))
			} else {
				require.False(t, f.proxy.Load() || f.include.Load())
				require.Equal(t, 2, f.client.Node.Query().CountX(ctx))
			}
		})
	}
}

func TestVerifiedForwardCreationChecksBothSettingsBeforeIssue(t *testing.T) {
	f := managedFixture(t)
	on, off := true, false
	opts := newForwardOptions()
	opts.Create.VerifySvcID = &on
	data := &node.Node{Name: "created", NodeType: "landing", ServerId: 99, Protocol: "vless", ProtocolId: "2"}
	opts.VerifySvcID = &off
	require.ErrorContains(t, f.logic.CreateNode(data, opts), "conflicting")
	opts.VerifySvcID = nil
	f.supported.Store(false)
	require.Error(t, f.logic.CreateNode(data, opts))
	require.Equal(t, 1, f.deletes)
	require.Empty(t, f.issuedGroup)
	f.supported.Store(true)
	f.ready.Store(true)
	require.NoError(t, f.logic.CreateNode(data, opts))
	require.True(t, f.proxy.Load() && f.include.Load())
	f.acknowledge(t, data.Id)
	f.awaitSync(t, data.Id, true)
	require.Zero(t, f.proxyWrites.Load(), "creation supplied both settings already")
}
