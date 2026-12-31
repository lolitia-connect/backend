package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ariga.io/entcache"
	"github.com/perfect-panel/server/internal/model/group"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/model/subscribe"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/uuidx"
	"github.com/perfect-panel/server/pkg/xerr"
	"go.uber.org/zap"
)

type GetServerUserListLogic struct {
	Logger        *zap.SugaredLogger
	ctx           context.Context
	svcCtx        *svc.ServiceContext
	request       RequestMeta
	response      ResponseMeta
	generation    string
	expiresAt     time.Time
	alyraRevision string
}

// NewGetServerUserListLogic Get user list
func NewGetServerUserListLogic(ctx context.Context, svcCtx *svc.ServiceContext, request RequestMeta) *GetServerUserListLogic {
	return &GetServerUserListLogic{
		Logger:   zap.S(),
		ctx:      ctx,
		svcCtx:   svcCtx,
		request:  request,
		response: NewResponseMeta(),
	}
}

func (l *GetServerUserListLogic) ResponseMeta() ResponseMeta {
	return l.response
}

// AlyraRevision also identifies an empty protected roster, which has no user to carry it.
func (l *GetServerUserListLogic) AlyraRevision() string {
	return l.alyraRevision
}

func placeholderServerUser(serverID int64, protocol, secret string) types.ServerUser {
	name := fmt.Sprintf("ppanel:server-user-placeholder:%d:%s:%s", serverID, strings.TrimSpace(protocol), secret)
	credential, _ := node.ProtocolCredential(protocol, uuidx.NewDeterministicUUID(name).String())
	return types.ServerUser{
		Id:   1,
		UUID: credential,
	}
}

func mergeSubscribeLists(lists ...[]*subscribe.Subscribe) []*subscribe.Subscribe {
	seen := make(map[int64]struct{})
	result := make([]*subscribe.Subscribe, 0)
	for _, list := range lists {
		for _, item := range list {
			if item == nil {
				continue
			}
			if _, ok := seen[item.Id]; ok {
				continue
			}
			seen[item.Id] = struct{}{}
			result = append(result, item)
		}
	}
	return result
}

func (l *GetServerUserListLogic) queryMatchedSubscribes(nodeIds []int64, nodeTags []string) ([]*subscribe.Subscribe, error) {
	var lists [][]*subscribe.Subscribe
	if len(nodeIds) > 0 {
		_, subs, err := l.svcCtx.Store.Subscribe().FilterList(l.ctx, &subscribe.FilterParams{
			Page: 1,
			Size: 9999,
			Node: nodeIds,
		})
		if err != nil {
			return nil, err
		}
		lists = append(lists, subs)
	}

	nodeTags = tool.RemoveDuplicateElements(nodeTags...)
	if len(nodeTags) > 0 {
		_, subs, err := l.svcCtx.Store.Subscribe().FilterList(l.ctx, &subscribe.FilterParams{
			Page: 1,
			Size: 9999,
			Tags: nodeTags,
		})
		if err != nil {
			return nil, err
		}
		lists = append(lists, subs)
	}

	return mergeSubscribeLists(lists...), nil
}

func (l *GetServerUserListLogic) GetServerUserList(req *types.GetServerUserListRequest) (resp *types.GetServerUserListResponse, err error) {
	if req == nil || req.ServerId <= 0 || req.Protocol == "" || req.ProtocolId == "" {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}
	key := fmt.Sprintf("%s%d:%s:%s", node.ServerUserListCacheKey, req.ServerId, req.Protocol, req.ProtocolId)
	result, err := l.svcCtx.NodeUserIndexes().LoadUserList(l.ctx, key, func(ctx context.Context) (any, error) {
		loader := NewGetServerUserListLogic(ctx, l.svcCtx, RequestMeta{})
		response, err := loader.loadServerUserList(req)
		if err != nil {
			return nil, err
		}
		return &serverUserListSnapshot{response: response, generation: loader.generation, expiresAt: loader.expiresAt, alyraRevision: loader.alyraRevision}, nil
	})
	if err != nil {
		return nil, err
	}
	snapshot := result.(*serverUserListSnapshot)
	l.generation, l.expiresAt, l.alyraRevision = snapshot.generation, snapshot.expiresAt, snapshot.alyraRevision
	current, err := node.ServerCacheGeneration(l.ctx, l.svcCtx.Redis, req.ServerId)
	if err != nil {
		return nil, err
	}
	if current != l.generation || !time.Now().Before(l.expiresAt) {
		return nil, node.ErrServerBusy
	}
	payload, err := json.Marshal(snapshot.response)
	if err != nil {
		return nil, err
	}
	if len(snapshot.response.Users) == 0 {
		payload = append(payload, l.alyraRevision...)
	}
	etag := tool.GenerateETag(payload)
	l.response.SetHeader("ETag", etag)
	if l.request.IfNoneMatch == etag {
		return nil, xerr.StatusNotModified
	}
	return snapshot.response, nil
}

type serverUserListSnapshot struct {
	response      *types.GetServerUserListResponse
	generation    string
	expiresAt     time.Time
	alyraRevision string
}

func (l *GetServerUserListLogic) loadServerUserList(req *types.GetServerUserListRequest) (resp *types.GetServerUserListResponse, err error) {
	l.generation, err = node.ServerCacheGeneration(l.ctx, l.svcCtx.Redis, req.ServerId)
	if err != nil {
		return nil, err
	}
	listener, err := loadAlyraListener(l.ctx, l.svcCtx, req.ServerId, req.Protocol, req.ProtocolId)
	if err != nil {
		return nil, err
	}
	if listener != nil {
		// Never consume or publish an unscoped cache entry on a protected listener.
		l.ctx = entcache.Skip(l.ctx)
		l.alyraRevision = listener.ingress.Revision
		l.expiresAt = time.Now().Add(node.ServerCacheTTL)
		return l.alyraUserList(req, listener)
	}
	cacheKey := fmt.Sprintf("%s%d:%s:%s", node.ServerUserListCacheKey, req.ServerId, req.Protocol, req.ProtocolId)
	started := time.Now()
	cache, lifetime, err := node.ReadServerCache(l.ctx, l.svcCtx.Redis, cacheKey, l.generation)
	if err != nil {
		return nil, err
	}
	l.expiresAt = started.Add(lifetime)
	if len(cache) > 0 {
		current, err := node.ServerCacheGeneration(l.ctx, l.svcCtx.Redis, req.ServerId)
		if err != nil {
			return nil, err
		}
		if current != l.generation {
			return nil, node.ErrServerBusy
		}
		etag := tool.GenerateETag(cache)
		resp = &types.GetServerUserListResponse{}
		//  Check If-None-Match header
		if match := l.request.IfNoneMatch; match == etag {
			return nil, xerr.StatusNotModified
		}
		l.response.SetHeader("ETag", etag)
		err = json.Unmarshal(cache, resp)
		if err != nil {
			l.Logger.Debugw("json unmarshal error", zap.Any("err", err.Error()))
			return nil, err
		}
		return resp, nil
	}
	server, err := l.svcCtx.Store.Node().FindOneServer(l.ctx, req.ServerId)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, fmt.Errorf("server not found")
	}
	l.expiresAt = time.Now().Add(node.ServerCacheTTL)

	_, nodes, err := l.svcCtx.Store.Node().FilterNodeList(l.ctx, &node.FilterNodeParams{
		Page:       1,
		Size:       1000,
		ServerId:   []int64{server.Id},
		Protocol:   req.Protocol,
		ProtocolId: req.ProtocolId,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			l.Logger.Debugw("filter node list timed out while refreshing server user list", zap.Error(err))
		} else {
			l.Logger.Debugw("filter node list error", zap.Error(err))
		}
		return nil, err
	}

	if len(nodes) == 0 {
		return &types.GetServerUserListResponse{
			Users: []types.ServerUser{placeholderServerUser(req.ServerId, req.Protocol, l.svcCtx.Config.Node.NodeSecret)},
		}, nil
	}

	// 收集所有唯一的节点组 ID
	nodeGroupMap := make(map[int64]bool) // nodeGroupId -> true
	var nodeIds []int64
	var nodeTags []string

	for _, n := range nodes {
		nodeIds = append(nodeIds, n.Id)
		if n.Tags != "" {
			nodeTags = append(nodeTags, strings.Split(n.Tags, ",")...)
		}
		// 收集节点组 ID
		if len(n.NodeGroupIds) > 0 {
			for _, gid := range n.NodeGroupIds {
				if gid > 0 {
					nodeGroupMap[gid] = true
				}
			}
		}
	}

	// 查询订阅：
	// 1. 如果有节点组，查询匹配这些节点组的订阅
	// 2. 如果没有节点组，查询使用节点 ID 或 tags 的订阅
	var subs []*subscribe.Subscribe
	// 将 nodeGroupMap 转换为 slice
	var nodeGroupIds []int64
	for gid := range nodeGroupMap {
		nodeGroupIds = append(nodeGroupIds, gid)
	}
	if len(nodeGroupIds) > 0 {
		// 节点组模式：查询 node_group_id 或 node_group_ids 匹配的订阅
		_, subs, err = l.svcCtx.Store.Subscribe().FilterListByNodeGroups(l.ctx, &subscribe.FilterByNodeGroupsParams{
			Page:         1,
			Size:         9999,
			NodeGroupIds: nodeGroupIds,
		})
		if err != nil {
			l.Logger.Debugw("filter list by node groups error", zap.Any("err", err.Error()))
			return nil, err
		}
	} else {
		// 传统模式：查询匹配节点 ID 或 tags 的订阅
		subs, err = l.queryMatchedSubscribes(nodeIds, nodeTags)
		if err != nil {
			l.Logger.Debugw("filter list error", zap.Any("err", err.Error()))
			return nil, err
		}
	}

	if len(subs) == 0 {
		return &types.GetServerUserListResponse{
			Users: []types.ServerUser{placeholderServerUser(req.ServerId, req.Protocol, l.svcCtx.Config.Node.NodeSecret)},
		}, nil
	}
	users := make([]types.ServerUser, 0)
	for _, sub := range subs {
		data, err := l.svcCtx.Store.User().FindUsersSubscribeBySubscribeId(l.ctx, sub.Id)
		if err != nil {
			return nil, err
		}
		for _, datum := range data {
			if !l.shouldIncludeServerUser(datum, nodeGroupIds) {
				continue
			}

			// 计算该用户的实际限速值（考虑按量限速规则）
			effectiveSpeedLimit := l.calculateEffectiveSpeedLimit(sub, datum)

			users = append(users, types.ServerUser{
				Id:          datum.Id,
				UUID:        datum.UUID,
				SpeedLimit:  effectiveSpeedLimit,
				DeviceLimit: sub.DeviceLimit,
			})
		}
	}

	// 处理过期订阅用户：如果当前节点属于过期节点组，添加符合条件的过期用户
	if len(nodeGroupIds) > 0 {
		expiredUsers, expiredSpeedLimit := l.getExpiredUsers(nodeGroupIds)
		for i := range expiredUsers {
			if expiredSpeedLimit > 0 {
				expiredUsers[i].SpeedLimit = expiredSpeedLimit
			}
		}
		users = append(users, expiredUsers...)
	}
	users, err = l.withEnabledOwners(users)
	if err != nil {
		return nil, err
	}
	for index := range users {
		users[index].UUID, err = node.ProtocolCredential(req.Protocol, users[index].UUID)
		if err != nil {
			return nil, err
		}
	}

	if len(users) == 0 {
		users = append(users, placeholderServerUser(req.ServerId, req.Protocol, l.svcCtx.Config.Node.NodeSecret))
	}
	resp = &types.GetServerUserListResponse{
		Users: users,
	}
	val, _ := json.Marshal(resp)
	etag := tool.GenerateETag(val)
	l.response.SetHeader("ETag", etag)
	published, err := node.PublishServerCache(l.ctx, l.svcCtx.Redis, req.ServerId, cacheKey, val, l.generation)
	if err != nil {
		return nil, err
	}
	if !published {
		return nil, node.ErrServerBusy
	}
	//  Check If-None-Match header
	if match := l.request.IfNoneMatch; match == etag {
		return nil, xerr.StatusNotModified
	}
	return resp, nil
}

func (l *GetServerUserListLogic) withEnabledOwners(users []types.ServerUser) ([]types.ServerUser, error) {
	result := make([]types.ServerUser, 0, len(users))
	for offset := 0; offset < len(users); offset += 500 {
		batch := users[offset:min(offset+500, len(users))]
		ids := make([]int64, 0, len(batch))
		for _, entry := range batch {
			ids = append(ids, entry.Id)
		}
		byID, err := l.enabledSubscriptions(ids)
		if err != nil {
			return nil, err
		}
		for _, entry := range batch {
			if subscription := byID[entry.Id]; subscription != nil && entry.UUID == subscription.UUID {
				result = append(result, entry)
			}
		}
	}
	return result, nil
}

func (l *GetServerUserListLogic) enabledSubscriptions(ids []int64) (map[int64]*user.Subscribe, error) {
	subscriptions, err := l.svcCtx.Store.User().FindSubscribesByIds(l.ctx, ids)
	if err != nil {
		return nil, err
	}
	ownerIDs := make([]int64, 0, len(subscriptions))
	for _, subscription := range subscriptions {
		if subscription != nil {
			ownerIDs = append(ownerIDs, subscription.UserId)
		}
	}
	owners, err := l.svcCtx.Store.User().FindUsersByIds(l.ctx, ownerIDs)
	if err != nil {
		return nil, err
	}
	enabled := make(map[int64]bool, len(owners))
	for _, owner := range owners {
		if owner != nil {
			enabled[owner.Id] = owner.DeletedAt == nil && owner.Enable != nil && *owner.Enable
		}
	}
	byID := make(map[int64]*user.Subscribe, len(subscriptions))
	for _, subscription := range subscriptions {
		if subscription != nil && subscription.Status < 4 && enabled[subscription.UserId] {
			byID[subscription.Id] = subscription
		}
	}
	return byID, nil
}

func (l *GetServerUserListLogic) shouldIncludeServerUser(userSub *user.Subscribe, serverNodeGroupIds []int64) bool {
	if userSub == nil {
		return false
	}

	if tool.Unix(userSub.ExpireTime) == 0 || userSub.ExpireTime.After(time.Now()) {
		return true
	}

	return l.canUseExpiredNodeGroup(userSub, serverNodeGroupIds)
}

func (l *GetServerUserListLogic) getExpiredUsers(serverNodeGroupIds []int64) ([]types.ServerUser, int64) {
	expiredGroup, err := l.svcCtx.Store.Group().FindExpiredNodeGroup(l.ctx)
	if err != nil {
		return nil, 0
	}

	if !tool.Contains(serverNodeGroupIds, expiredGroup.Id) {
		return nil, 0
	}

	expiredSubs, err := l.svcCtx.Store.User().FindUserSubscribesByStatus(l.ctx, 3)
	if err != nil {
		l.Logger.Debugw("query expired subscriptions failed", zap.Any("err", err.Error()))
		return nil, 0
	}

	users := make([]types.ServerUser, 0)
	seen := make(map[int64]bool)
	for _, userSub := range expiredSubs {
		if !l.checkExpiredUserEligibility(userSub, expiredGroup) {
			continue
		}
		if seen[userSub.Id] {
			continue
		}
		seen[userSub.Id] = true
		users = append(users, types.ServerUser{
			Id:   userSub.Id,
			UUID: userSub.UUID,
		})
	}

	return users, int64(expiredGroup.SpeedLimit)
}

func (l *GetServerUserListLogic) checkExpiredUserEligibility(userSub *user.Subscribe, expiredGroup *group.NodeGroup) bool {
	expiredDays := int(time.Since(userSub.ExpireTime).Hours() / 24)
	if expiredDays > expiredGroup.ExpiredDaysLimit {
		return false
	}

	if expiredGroup.MaxTrafficGBExpired != nil && *expiredGroup.MaxTrafficGBExpired > 0 {
		usedTrafficGB := (userSub.ExpiredDownload + userSub.ExpiredUpload) / (1024 * 1024 * 1024)
		if usedTrafficGB >= *expiredGroup.MaxTrafficGBExpired {
			return false
		}
	}

	return true
}

func (l *GetServerUserListLogic) canUseExpiredNodeGroup(userSub *user.Subscribe, serverNodeGroupIds []int64) bool {
	expiredGroup, err := l.svcCtx.Store.Group().FindExpiredNodeGroup(l.ctx)
	if err != nil {
		return false
	}

	if !tool.Contains(serverNodeGroupIds, expiredGroup.Id) {
		return false
	}

	expiredDays := int(time.Since(userSub.ExpireTime).Hours() / 24)
	if expiredDays > expiredGroup.ExpiredDaysLimit {
		return false
	}

	if expiredGroup.MaxTrafficGBExpired != nil && *expiredGroup.MaxTrafficGBExpired > 0 {
		usedTrafficGB := (userSub.ExpiredDownload + userSub.ExpiredUpload) / (1024 * 1024 * 1024)
		if usedTrafficGB >= *expiredGroup.MaxTrafficGBExpired {
			return false
		}
	}

	return true
}

// calculateEffectiveSpeedLimit 计算用户的实际限速值（考虑按量限速规则）
func (l *GetServerUserListLogic) calculateEffectiveSpeedLimit(sub *subscribe.Subscribe, userSub *user.Subscribe) int64 {
	baseSpeedLimit := sub.SpeedLimit

	// 解析 traffic_limit 规则
	if sub.TrafficLimit == "" {
		return baseSpeedLimit
	}

	var trafficLimitRules []types.TrafficLimit
	if err := json.Unmarshal([]byte(sub.TrafficLimit), &trafficLimitRules); err != nil {
		l.Logger.Debugw("failed to unmarshal traffic_limit",
			zap.Any("err", err.Error()),
			zap.Any("traffic_limit", sub.TrafficLimit))
		return baseSpeedLimit
	}

	if len(trafficLimitRules) == 0 {
		return baseSpeedLimit
	}

	// 查询用户指定时段的流量使用情况
	now := time.Now()
	for _, rule := range trafficLimitRules {
		var startTime, endTime time.Time

		if rule.StatType == "hour" {
			// 按小时统计：根据 StatValue 计算时间范围（往前推 N 小时）
			if rule.StatValue <= 0 {
				continue
			}
			// 从当前时间往前推 StatValue 小时
			startTime = now.Add(-time.Duration(rule.StatValue) * time.Hour)
			endTime = now
		} else if rule.StatType == "day" {
			// 按天统计：根据 StatValue 计算时间范围（往前推 N 天）
			if rule.StatValue <= 0 {
				continue
			}
			// 从当前时间往前推 StatValue 天
			startTime = now.AddDate(0, 0, -int(rule.StatValue))
			endTime = now
		} else {
			continue
		}

		usedTraffic, err := l.svcCtx.Store.TrafficLog().SumByUserSubscribeAndTimeRange(l.ctx, userSub.UserId, userSub.Id, startTime, endTime)
		if err != nil {
			l.Logger.Errorw("failed to query traffic usage",
				zap.Any("err", err.Error()),
				zap.Any("user_id", userSub.UserId),
				zap.Any("subscribe_id", userSub.Id))
			continue
		}
		upload, download := int64(0), int64(0)
		if usedTraffic != nil {
			upload = usedTraffic.Upload
			download = usedTraffic.Download
		}

		// 计算已使用流量（GB）
		usedGB := float64(upload+download) / (1024 * 1024 * 1024)

		// 如果已使用流量达到或超过阈值，应用限速
		if usedGB >= float64(rule.TrafficUsage) {
			// 如果规则限速大于0，应用该限速
			if rule.SpeedLimit > 0 {
				// 如果基础限速为0（无限速）或规则限速更严格，使用规则限速
				if baseSpeedLimit == 0 || rule.SpeedLimit < baseSpeedLimit {
					return rule.SpeedLimit
				}
			}
		}
	}

	return baseSpeedLimit
}
