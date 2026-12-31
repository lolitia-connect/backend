package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAlyraProjectionMatchesJSONAndSSEThroughoutTransitions(t *testing.T) {
	f := newNodeHTTPFixture(t)
	ctx := t.Context()
	db := f.service.Store.Ent()
	// Warm both the merged roster and the device index before enabling protection.
	legacy := f.seedServedUser(t)
	lease := f.request(http.MethodPost, f.v1("device"), fmt.Appendf(nil, `{"uid":%d,"ip":"192.0.2.1"}`, legacy.ID), ut.Header{Key: "Content-Type", Value: "application/json"})
	require.Contains(t, lease.Body.String(), `"allowed":true`)
	line := func(tag string) *ent.Node {
		return db.Node.Create().SetServerID(f.serverID).SetProtocol("vless").SetProtocolID("edge").SetTags(tag).SaveX(ctx)
	}
	a, b := line("west,"), line("east,travel,")
	disabled := line("unused")
	db.Node.UpdateOne(disabled).SetEnabled(false).ExecX(ctx)
	bind := func(n *ent.Node, id string) *ent.AlyraBinding {
		return db.AlyraBinding.Create().SetNodeID(n.ID).SetAPIURL("https://panel.test").SetForwardID(id).SetSessionID("session-" + id).SetVerifySvcID(true).SaveX(ctx)
	}
	bindingA, bindingB := bind(a, "svc-A"), bind(b, "svc-B")
	owner := db.User.Create().SetPassword("fixture").SetEnable(true).SaveX(ctx)
	member := func(num int64, direct, tags string) *ent.UserSubscribe {
		plan := db.Subscribe.Create().SetNodes(direct).SetNodeTags(tags).SetSpeedLimit(45).SetDeviceLimit(3).SaveX(ctx)
		return db.UserSubscribe.Create().SetUserID(owner.ID).SetOrderID(num).SetSubscribeID(plan.ID).
			SetUUID(fmt.Sprintf("00000000-0000-4000-8000-%012d", num)).SetStatus(1).SaveX(ctx)
	}
	onlyA := member(2, fmt.Sprint(a.ID), "")
	onlyB := member(3, "", "east")
	both := member(4, fmt.Sprint(a.ID), "travel,west")
	member(5, fmt.Sprint(disabled.ID), "not-east")
	configURL := fmt.Sprintf("/v2/server/%d?secret_key=%s&protocols=vless:edge", f.serverID, testNodeSecret)
	for _, url := range []string{configURL, f.v1("user")} {
		require.Equal(t, http.StatusNotAcceptable, f.request(http.MethodGet, url, nil).Code, "old JSON clients cannot enforce shared-listener scopes")
	}
	get := func(url string, headers ...ut.Header) *ut.ResponseRecorder {
		headers = append(headers, ut.Header{Key: "X-Node-Alyra-Ingress", Value: "1"})
		return f.request(http.MethodGet, url, nil, headers...)
	}
	var configTag, userTag string
	fetch := func() (*types.AlyraIngress, []types.ServerUser) {
		t.Helper()
		config := get(configURL, ut.Header{Key: "If-None-Match", Value: configTag})
		require.Equal(t, http.StatusOK, config.Code)
		var decoded struct {
			Data types.QueryServerConfigResponse
		}
		require.NoError(t, json.Unmarshal(config.Body.Bytes(), &decoded))
		require.Len(t, decoded.Data.Protocols, 1)
		configTag = string(config.Header().Peek("ETag"))
		response := get(f.v1("user"), ut.Header{Key: "If-None-Match", Value: userTag})
		require.Equal(t, http.StatusOK, response.Code)
		userTag = string(response.Header().Peek("ETag"))
		var users types.GetServerUserListResponse
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &users))
		require.NotNil(t, users.Users)
		policy := decoded.Data.Protocols[0].AlyraIngress
		snapshot, err := buildServerDownlinkSnapshot(ctx, f.service, f.serverID)
		require.NoError(t, err)
		var frame bytes.Buffer
		require.NoError(t, writeDownlinkEvent(&frame, serverDownlinkEvent{Type: "server.snapshot", Snapshot: snapshot}))
		var event serverDownlinkEvent
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(frame.String(), "event: server.snapshot\ndata: ")), &event))
		require.Equal(t, policy, event.Snapshot.Config.Protocols[0].AlyraIngress)
		require.Nil(t, event.Snapshot.Config.Protocols[1].AlyraIngress)
		require.Equal(t, users.Users, event.Snapshot.Users["vless:edge"])
		if policy != nil {
			require.Equal(t, policy.Revision, string(response.Header().Peek("X-Node-Alyra-Revision")))
			require.NotContains(t, event.Snapshot.Alive["vless:edge"], legacy.ID)
		} else {
			require.Empty(t, response.Header().Peek("X-Node-Alyra-Revision"))
		}
		return policy, users.Users
	}
	policy, users := fetch()
	require.NotNil(t, policy)
	require.NotEmpty(t, policy.Revision)
	require.Equal(t, map[string]string{"svc-A": fmt.Sprint(a.ID), "svc-B": fmt.Sprint(b.ID)}, policy.Services)
	require.False(t, policy.AllowPlain)
	want := func(sub *ent.UserSubscribe, plain bool, services ...string) types.ServerUser {
		return types.ServerUser{Id: sub.ID, UUID: sub.UUID, SpeedLimit: 45, DeviceLimit: 3,
			AlyraAccess: &types.AlyraAccess{Revision: policy.Revision, AllowPlain: plain, ServiceIDs: append([]string{}, services...)}}
	}
	require.Equal(t, []types.ServerUser{want(onlyA, false, "svc-A"), want(onlyB, false, "svc-B"), want(both, false, "svc-A", "svc-B")}, users)
	proto := ut.Header{Key: "Accept", Value: protobufContentType}
	for _, target := range []string{configURL, f.v1("user"), f.v1("config")} {
		response := get(target, proto)
		require.Equal(t, http.StatusNotAcceptable, response.Code)
		require.Empty(t, response.Header().Peek("ETag"))
	}
	require.Equal(t, http.StatusNotAcceptable, get(f.v1("config")).Code)
	require.Equal(t, http.StatusOK, get(strings.Replace(configURL, "vless:edge", "vless:alt", 1), proto).Code)
	require.Equal(t, http.StatusNotModified, get(f.v1("user"), ut.Header{Key: "If-None-Match", Value: userTag}).Code)

	db.AlyraBinding.UpdateOne(bindingB).SetVerifySvcID(false).SetSvcIDPending(true).ExecX(ctx)
	policy, users = fetch()
	require.False(t, policy.AllowPlain)
	require.Equal(t, []types.ServerUser{want(onlyA, false, "svc-A"), want(both, false, "svc-A")}, users)
	db.AlyraBinding.UpdateOne(bindingB).SetSvcIDPending(false).ExecX(ctx)
	policy, users = fetch()
	require.True(t, policy.AllowPlain)
	require.Equal(t, map[string]string{"svc-A": fmt.Sprint(a.ID)}, policy.Services)
	require.Equal(t, []types.ServerUser{want(onlyA, false, "svc-A"), want(onlyB, true), want(both, true, "svc-A")}, users)

	db.Node.UpdateOne(b).SetEnabled(false).ExecX(ctx)
	db.Node.UpdateOne(disabled).SetEnabled(true).ExecX(ctx)
	previous := policy.Revision
	policy, _ = fetch()
	require.True(t, policy.AllowPlain)
	require.NotEqual(t, previous, policy.Revision, "exchanging plain nodes must change the revision")
	db.Node.UpdateOne(disabled).SetEnabled(false).ExecX(ctx)
	db.AlyraBinding.UpdateOne(bindingA).SetSvcIDPending(true).ExecX(ctx)
	policy, users = fetch()
	require.False(t, policy.AllowPlain)
	require.Empty(t, users, "pending-only listeners must not emit a placeholder")
	db.AlyraBinding.UpdateOne(bindingA).SetSvcIDPending(false).SetVerifySvcID(false).ExecX(ctx)
	require.NoError(t, node.InvalidateServerCaches(ctx, f.service.Redis, f.serverID))
	policy, users = fetch()
	require.Nil(t, policy)
	for _, u := range users {
		require.Nil(t, u.AlyraAccess)
	}
	require.Equal(t, http.StatusOK, get(f.v1("user"), proto).Code)
}

func TestAlyraSnapshotDiscardsMismatchedEmptyRoster(t *testing.T) {
	f := newNodeHTTPFixture(t)
	ctx := t.Context()
	db := f.service.Store.Ent()
	n := db.Node.Create().SetServerID(f.serverID).SetProtocol("vless").SetProtocolID("edge").SaveX(ctx)
	binding := db.AlyraBinding.Create().SetNodeID(n.ID).SetAPIURL("https://panel.test").SetForwardID("original").SetSessionID("entry").SetVerifySvcID(true).SaveX(ctx)
	changed := false
	db.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			result, err := next.Query(ctx, q)
			if _, ok := q.(*ent.NodeQuery); ok && !changed {
				changed = true
				if err := db.AlyraBinding.UpdateOne(binding).SetForwardID("replacement").Exec(ctx); err != nil {
					return nil, err
				}
			}
			return result, err
		})
	}))
	snapshot, err := buildServerDownlinkSnapshot(ctx, f.service, f.serverID)
	require.ErrorIs(t, err, node.ErrServerBusy)
	require.Nil(t, snapshot)
	snapshot, err = buildServerDownlinkSnapshot(ctx, f.service, f.serverID)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"replacement": fmt.Sprint(n.ID)}, snapshot.Config.Protocols[0].AlyraIngress.Services)
	require.Equal(t, []types.ServerUser{}, snapshot.Users["vless:edge"])
}
