package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAlyraRosterScopesOverridesBackupsPublicAndExpiredGroups(t *testing.T) {
	ctx := t.Context()
	service, server, _ := nodeLogicFixture(t, node.Protocol{Type: "nowhere", Id: "edge", Port: 443, Enable: true, Security: "tls", CertMode: "self"})
	db := service.Store.Ent()
	db.System.Create().SetCategory("group").SetKey("enabled").SetValue("true").SetDesc("").SaveX(ctx)
	primary := db.NodeGroup.Create().SetName("Primary").SaveX(ctx)
	override := db.NodeGroup.Create().SetName("Override").SaveX(ctx)
	backup := db.NodeGroup.Create().SetName("Backup").SaveX(ctx)
	grace := db.NodeGroup.Create().SetName("Grace").SetIsExpiredGroup(true).SetExpiredDaysLimit(2).SetMaxTrafficGBExpired(1).SetSpeedLimit(1024).SaveX(ctx)
	line := func(id string, groups ...int64) *ent.Node {
		t.Helper()
		n := db.Node.Create().SetServerID(server.ID).SetProtocol("nowhere").SetProtocolID("edge").SetNodeGroupIds(groups).SaveX(ctx)
		if id != "" {
			db.AlyraBinding.Create().SetNodeID(n.ID).SetAPIURL("https://panel.test").SetForwardID(id).SetSessionID("entry-" + id).SetVerifySvcID(true).SaveX(ctx)
		}
		return n
	}
	line("primary", primary.ID)
	line("override", override.ID)
	line("backup", backup.ID)
	line("grace", grace.ID)
	line("")
	disabled := line("disabled", primary.ID)
	db.Node.UpdateOne(disabled).SetEnabled(false).ExecX(ctx)
	plan := db.Subscribe.Create().SetNodeGroupID(primary.ID).SetNodeGroupIds([]int64{backup.ID, backup.ID}).SetSpeedLimit(50).SetDeviceLimit(2).SaveX(ctx)
	account := db.User.Create().SetPassword("fixture").SetEnable(true).SaveX(ctx)
	now := time.Now()
	member := func(order int64) *ent.UserSubscribeCreate {
		return db.UserSubscribe.Create().SetUserID(account.ID).SetSubscribeID(plan.ID).SetOrderID(order).
			SetStatus(1).SetExpireTime(now.Add(time.Hour)).SetUUID(fmt.Sprintf("00000000-0000-4000-8000-%012d", order))
	}
	regular := member(1).SaveX(ctx)
	reassigned := member(2).SetNodeGroupID(override.ID).SaveX(ctx)
	expired := member(3).SetStatus(3).SetExpireTime(now.Add(-time.Hour)).SaveX(ctx)
	member(4).SetStatus(3).SetExpireTime(now.Add(-time.Hour)).SetExpiredDownload(1 << 30).SaveX(ctx)
	member(5).SetStatus(3).SetExpireTime(now.Add(-4 * 24 * time.Hour)).SaveX(ctx)
	member(6).SetStatus(2).SaveX(ctx)
	expiredBeforeSweep := member(7).SetExpireTime(now.Add(-time.Hour)).SaveX(ctx)
	disabledOwner := db.User.Create().SetPassword("fixture").SetEnable(false).SaveX(ctx)
	member(8).SetUserID(disabledOwner.ID).SaveX(ctx)
	member(9).SetStatus(4).SaveX(ctx)
	member(10).SetTraffic(10).SetDownload(10).SaveX(ctx)
	request := &types.GetServerUserListRequest{ServerCommon: types.ServerCommon{ServerId: server.ID, Protocol: "nowhere", ProtocolId: "edge"}}
	logic := NewGetServerUserListLogic(ctx, service, RequestMeta{})
	response, err := logic.GetServerUserList(request)
	require.NoError(t, err)
	revision := logic.AlyraRevision()
	require.NotEmpty(t, revision)
	want := func(sub *ent.UserSubscribe, speed, devices int64, plain bool, ids ...string) types.ServerUser {
		return types.ServerUser{Id: sub.ID, UUID: strings.ReplaceAll(sub.UUID, "-", ""), SpeedLimit: speed, DeviceLimit: devices,
			AlyraAccess: &types.AlyraAccess{ServiceIDs: ids, AllowPlain: plain, Revision: revision}}
	}
	require.Equal(t, []types.ServerUser{
		want(regular, 50, 2, true, "backup", "primary"),
		want(reassigned, 50, 2, true, "backup", "override"),
		want(expired, 8, 0, false, "grace"),
		want(expiredBeforeSweep, 8, 0, false, "grace"),
	}, response.Users)
}

func TestAlyraRosterKeepsLegacyAndGroupedAssignmentsSeparate(t *testing.T) {
	ctx := t.Context()
	service, server, _ := nodeLogicFixture(t, node.Protocol{Type: "vless", Id: "edge", Port: 443, Enable: true})
	db := service.Store.Ent()
	group := db.NodeGroup.Create().SetName("Group").SaveX(ctx)
	grouped := db.Node.Create().SetServerID(server.ID).SetProtocol("vless").SetProtocolID("edge").SetNodeGroupIds([]int64{group.ID}).SetTags("shared").SaveX(ctx)
	db.AlyraBinding.Create().SetNodeID(grouped.ID).SetAPIURL("https://panel.test").SetForwardID("grouped").SetSessionID("session").SetVerifySvcID(true).SaveX(ctx)
	db.Node.Create().SetServerID(server.ID).SetProtocol("vless").SetProtocolID("edge").SetTags("shared").SaveX(ctx)
	legacy := db.Subscribe.Create().SetNodeTags("shared").SaveX(ctx)
	unrelated := db.Subscribe.Create().SetNodeTags("elsewhere").SaveX(ctx)
	owner := db.User.Create().SetPassword("fixture").SetEnable(true).SaveX(ctx)
	tagged := db.UserSubscribe.Create().SetUserID(owner.ID).SetOrderID(1).SetSubscribeID(legacy.ID).SetStatus(1).SetUUID("00000000-0000-4000-8000-000000000001").SaveX(ctx)
	override := db.UserSubscribe.Create().SetUserID(owner.ID).SetOrderID(2).SetSubscribeID(unrelated.ID).SetNodeGroupID(group.ID).SetStatus(1).SetUUID("00000000-0000-4000-8000-000000000002").SaveX(ctx)
	request := &types.GetServerUserListRequest{ServerCommon: types.ServerCommon{ServerId: server.ID, Protocol: "vless", ProtocolId: "edge"}}
	logic := NewGetServerUserListLogic(ctx, service, RequestMeta{})
	response, err := logic.GetServerUserList(request)
	require.NoError(t, err)
	require.Len(t, response.Users, 2)
	require.Equal(t, tagged.ID, response.Users[0].Id)
	require.True(t, response.Users[0].AlyraAccess.AllowPlain)
	require.Empty(t, response.Users[0].AlyraAccess.ServiceIDs)
	require.Equal(t, override.ID, response.Users[1].Id)
	require.False(t, response.Users[1].AlyraAccess.AllowPlain)
	require.Equal(t, []string{"grouped"}, response.Users[1].AlyraAccess.ServiceIDs)

	db.UserSubscribe.UpdateOne(override).SetUUID(tagged.UUID).ExecX(ctx)
	ambiguous, err := NewGetServerUserListLogic(ctx, service, RequestMeta{}).GetServerUserList(request)
	require.ErrorContains(t, err, "ambiguous subscription credential")
	require.Nil(t, ambiguous)

	db.UserSubscribe.UpdateOne(override).SetUUID(override.UUID).SetNodeGroupID(0).ExecX(ctx)
	db.UserSubscribe.UpdateOne(tagged).SetStatus(4).ExecX(ctx)
	refetch := NewGetServerUserListLogic(ctx, service, RequestMeta{IfNoneMatch: logic.ResponseMeta().Headers["ETag"]})
	response, err = refetch.GetServerUserList(request)
	require.NoError(t, err)
	require.Equal(t, logic.AlyraRevision(), refetch.AlyraRevision())
	require.Equal(t, []types.ServerUser{}, response.Users)
}

func TestAlyraRosterRejectsPartialAndChangedMembership(t *testing.T) {
	ctx := t.Context()
	service, server, cache := nodeLogicFixture(t, node.Protocol{Type: "vless", Id: "edge", Port: 443, Enable: true})
	db := service.Store.Ent()
	endpoint := db.Node.Create().SetServerID(server.ID).SetProtocol("vless").SetProtocolID("edge").SaveX(ctx)
	binding := db.AlyraBinding.Create().SetNodeID(endpoint.ID).SetAPIURL("https://panel.test").SetForwardID("old").SetSessionID("entry").SetVerifySvcID(true).SaveX(ctx)
	owner := db.User.Create().SetPassword("fixture").SetEnable(true).SaveX(ctx)
	plan := db.Subscribe.Create().SetNodes(fmt.Sprint(endpoint.ID)).SaveX(ctx)
	db.UserSubscribe.Create().SetUserID(owner.ID).SetOrderID(1).SetSubscribeID(plan.ID).SetStatus(1).SetUUID("00000000-0000-4000-8000-000000000001").SaveX(ctx)
	request := &types.GetServerUserListRequest{ServerCommon: types.ServerCommon{ServerId: server.ID, Protocol: "vless", ProtocolId: "edge"}}
	unavailable := errors.New("membership unavailable")
	stage := "bindings"
	db.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			switch q.(type) {
			case *ent.AlyraBindingQuery:
				if stage == "bindings" {
					return nil, unavailable
				}
			case *ent.UserQuery:
				switch stage {
				case "accounts":
					return nil, unavailable
				case "mapping":
					if err := db.AlyraBinding.UpdateOne(binding).SetForwardID("new").Exec(ctx); err != nil {
						return nil, err
					}
				case "generation":
					if err := node.InvalidateServerCaches(ctx, service.Redis, server.ID); err != nil {
						return nil, err
					}
				}
			}
			return next.Query(ctx, q)
		})
	}))
	for _, stage = range []string{"bindings", "accounts", "mapping", "generation"} {
		response, err := NewGetServerUserListLogic(ctx, service, RequestMeta{}).GetServerUserList(request)
		if stage == "bindings" || stage == "accounts" {
			require.ErrorIs(t, err, unavailable, stage)
		} else {
			require.ErrorIs(t, err, node.ErrServerBusy, stage)
		}
		require.Nil(t, response)
		require.False(t, cache.Exists(fmt.Sprintf("%s%d:vless:edge", node.ServerUserListCacheKey, server.ID)))
	}
	stage = ""
	response, err := NewGetServerUserListLogic(ctx, service, RequestMeta{}).GetServerUserList(request)
	require.NoError(t, err)
	require.Len(t, response.Users, 1)
	require.Equal(t, []string{"new"}, response.Users[0].AlyraAccess.ServiceIDs)
}

func TestAlyraProjectionRejectsAmbiguousOrInvalidServices(t *testing.T) {
	n := func(id int64, service string) *ent.Node {
		return &ent.Node{ID: id, Enabled: true, Edges: ent.NodeEdges{AlyraBinding: &ent.AlyraBinding{VerifySvcID: true, ForwardID: service}}}
	}
	for _, id := range []string{"", strings.Repeat("界", 43), "\xff"} {
		_, err := projectAlyraListener([]*ent.Node{n(1, id)})
		require.Error(t, err)
	}
	_, err := projectAlyraListener([]*ent.Node{n(1, "shared"), n(2, "shared")})
	require.Error(t, err)
}
