package server

import (
	"math"
	"slices"
	"time"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/group"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/model/subscribe"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/tool"
)

func (l *GetServerUserListLogic) findGraceGroup(nodes []*node.Node) (*group.NodeGroup, error) {
	grace, err := l.svcCtx.Store.Group().FindExpiredNodeGroup(l.ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if n.Enabled != nil && *n.Enabled && slices.Contains(n.NodeGroupIds, grace.Id) {
			return grace, nil
		}
	}
	return nil, nil
}

func (l *GetServerUserListLogic) getGraceUsers(grace *group.NodeGroup, now time.Time) ([]types.ServerUser, error) {
	subs, err := l.svcCtx.Store.Ent().UserSubscribe.Query().Where(user.ExpiredSubscriptionCandidates(grace.GraceCutoff(now), now)).All(l.ctx)
	if err != nil {
		return nil, err
	}
	subs = slices.DeleteFunc(subs, func(sub *ent.UserSubscribe) bool {
		return !grace.AllowsGraceAccess(sub.ExpireTime, sub.ExpiredUpload, sub.ExpiredDownload, now)
	})
	if len(subs) == 0 {
		return nil, nil
	}
	planIDs := make([]int64, 0, len(subs))
	for _, sub := range subs {
		planIDs = append(planIDs, sub.SubscribeID)
	}
	plans, err := l.svcCtx.Store.Subscribe().FindByIds(l.ctx, tool.RemoveDuplicateElements(planIDs...))
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*subscribe.Subscribe, len(plans))
	for _, plan := range plans {
		byID[plan.Id] = plan
	}
	users := make([]types.ServerUser, 0, len(subs))
	for _, sub := range subs {
		users = append(users, types.ServerUser{
			Id:         sub.ID,
			UUID:       sub.UUID,
			SpeedLimit: l.graceSpeedLimit(grace.SpeedLimit, byID[sub.SubscribeID], sub.UserID, sub.ID),
		})
	}
	return users, nil
}

func (l *GetServerUserListLogic) graceSpeedLimit(groupKiBPerSecond int, plan *subscribe.Subscribe, userID, subscriptionID int64) int64 {
	var groupMbps int64
	if groupKiBPerSecond > 0 {
		// speed_limit is an integer Mbps; zero would disable a positive cap.
		groupMbps = max(1, min(int64(groupKiBPerSecond), math.MaxInt64/1024)*1024/125_000)
	}
	if plan == nil || groupMbps == 1 {
		return groupMbps
	}
	planMbps := l.calculateEffectiveSpeedLimit(plan, userID, subscriptionID)
	if groupMbps == 0 {
		return max(0, planMbps)
	}
	if planMbps <= 0 {
		return groupMbps
	}
	return min(groupMbps, planMbps)
}
