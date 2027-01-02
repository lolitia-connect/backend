package subscribe

import (
	"context"
	"strings"
	"time"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/group"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type QueryUserSubscribeNodeListLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Get user subscribe node info
func NewQueryUserSubscribeNodeListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QueryUserSubscribeNodeListLogic {
	return &QueryUserSubscribeNodeListLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QueryUserSubscribeNodeListLogic) QueryUserSubscribeNodeList() (resp *types.QueryUserSubscribeNodeListResponse, err error) {
	u, ok := l.ctx.Value(constant.CtxKeyUser).(*user.User)
	if !ok {
		l.Logger.Debugw("node list request rejected", zap.String("reason", "request has no authenticated user"))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidAccess), "Invalid Access")
	}

	now := time.Now()
	graceCutoff := now
	expiredGroup, err := l.svcCtx.Store.Group().FindExpiredNodeGroup(l.ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, errors.Wrap(xerr.NewErrCode(xerr.DatabaseQueryError), "expired node group lookup failed")
	}
	if expiredGroup != nil && group.IsNodeGroupTypeAccessible(expiredGroup.Type, group.NodeGroupAccessApp) {
		graceCutoff = expiredGroup.GraceCutoff(now)
	} else {
		expiredGroup = nil
	}
	userSubscribes, err := l.svcCtx.Store.User().FindNodeCatalogSubscriptions(l.ctx, u.Id, now, graceCutoff)
	if err != nil {
		l.Logger.Debugw("user subscribe query failed", zap.Int64("user_id", u.Id), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "DB_ERROR")
	}

	resp = &types.QueryUserSubscribeNodeListResponse{}
	var expiredErr error
	for _, userSubscribe := range userSubscribes {
		nodes, err := l.getServers(userSubscribe, expiredGroup, now)
		if err != nil {
			var code *xerr.CodeError
			if errors.As(err, &code) && code.GetErrCode() == xerr.SubscribeExpired {
				expiredErr = err
				continue
			}
			return nil, err
		}
		userSubscribeInfo := types.UserSubscribeInfo{
			Id:               userSubscribe.Id,
			Nodes:            nodes,
			Traffic:          userSubscribe.Traffic,
			TrafficUnlimited: userSubscribe.TrafficUnlimited,
			Upload:           userSubscribe.Upload,
			Download:         userSubscribe.Download,
			Token:            userSubscribe.Token,
			UserId:           userSubscribe.UserId,
			OrderId:          userSubscribe.OrderId,
			SubscribeId:      userSubscribe.SubscribeId,
			StartTime:        tool.Unix(userSubscribe.StartTime),
			ExpireTime:       tool.Unix(userSubscribe.ExpireTime),
			Status:           userSubscribe.Status,
			CreatedAt:        tool.Unix(userSubscribe.CreatedAt),
			UpdatedAt:        tool.Unix(userSubscribe.UpdatedAt),
		}

		if userSubscribe.FinishedAt != nil {
			userSubscribeInfo.FinishedAt = tool.UnixPtr(userSubscribe.FinishedAt)
		}

		if l.svcCtx.Config.Register.EnableTrial && l.svcCtx.Config.Register.TrialSubscribe == userSubscribe.SubscribeId {
			userSubscribeInfo.IsTryOut = true
		}
		resp.List = append(resp.List, userSubscribeInfo)
	}
	if len(resp.List) == 0 && expiredErr != nil {
		return nil, expiredErr
	}

	return
}

func (l *QueryUserSubscribeNodeListLogic) getServers(userSub *user.Subscribe, expiredGroup *group.NodeGroup, now time.Time) (userSubscribeNodes []*types.UserSubscribeNodeInfo, err error) {
	userSubscribeNodes = make([]*types.UserSubscribeNodeInfo, 0)
	if user.HasSubscriptionExpired(userSub.ExpireTime, now) {
		return l.createExpiredServers(userSub, expiredGroup, now)
	}
	if l.isTrafficExhausted(userSub) {
		return nil, xerr.NewErrCode(xerr.TrafficExhausted)
	}

	subDetails, err := l.svcCtx.Store.Subscribe().FindOne(l.ctx, userSub.SubscribeId)
	if err != nil {
		l.Logger.Debugw("subscribe lookup failed", zap.Int64("subscribe_id", userSub.SubscribeId), logging.Err(err))
		// Continue with tag-based filtering
	}
	nodeIds := tool.StringToInt64Slice(subDetails.Nodes)
	tags := strings.Split(subDetails.NodeTags, ",")
	cleanTags := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag != "" {
			cleanTags = append(cleanTags, tag)
		}
	}
	tags = cleanTags

	enable := true

	nodes, err := l.filterSubscribeNodes(nodeIds, tags, enable)
	if err != nil {
		l.Logger.Debugw("subscribe node filtering failed", logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find server details error: %v", err.Error())
	}

	// Process nodes and create response
	if len(nodes) > 0 {
		var serverMapIds = make(map[int64]*node.Server)
		for _, n := range nodes {
			serverMapIds[n.ServerId] = nil
		}
		var serverIds []int64
		for k := range serverMapIds {
			serverIds = append(serverIds, k)
		}

		servers, err := l.svcCtx.Store.Node().QueryServerList(l.ctx, serverIds)
		if err != nil {
			l.Logger.Debugw("server list query failed", logging.Err(err))
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find server details error: %v", err.Error())
		}

		for _, s := range servers {
			serverMapIds[s.Id] = s
		}

		for _, n := range nodes {
			server := serverMapIds[n.ServerId]
			if server == nil {
				continue
			}
			credential, err := node.ProtocolCredential(n.Protocol, userSub.UUID)
			if err != nil {
				return nil, err
			}
			userSubscribeNode := &types.UserSubscribeNodeInfo{
				Id:              n.Id,
				Name:            n.Name,
				Uuid:            credential,
				Protocol:        n.Protocol,
				Protocols:       server.Protocols,
				Port:            n.Port,
				Address:         n.Address,
				Tags:            strings.Split(n.Tags, ","),
				Country:         server.Country,
				City:            server.City,
				Latitude:        server.Latitude,
				Longitude:       server.Longitude,
				LongitudeCenter: server.LongitudeCenter,
				LatitudeCenter:  server.LatitudeCenter,
				CreatedAt:       n.CreatedAt.Unix(),
			}
			userSubscribeNodes = append(userSubscribeNodes, userSubscribeNode)
		}
	}

	l.Logger.Debugw("subscribe nodes loaded", zap.Int("node_count", len(nodes)))
	return userSubscribeNodes, nil
}

func (l *QueryUserSubscribeNodeListLogic) filterSubscribeNodes(nodeIds []int64, tags []string, enable bool) ([]*node.Node, error) {
	addNodes := func(result []*node.Node, seen map[int64]struct{}, items []*node.Node) []*node.Node {
		for _, item := range items {
			if item == nil {
				continue
			}
			if _, ok := seen[item.Id]; ok {
				continue
			}
			seen[item.Id] = struct{}{}
			result = append(result, item)
		}
		return result
	}

	if len(nodeIds) == 0 && len(tags) == 0 {
		_, nodes, err := l.svcCtx.Store.Node().FilterNodeList(l.ctx, &node.FilterNodeParams{
			Page:    0,
			Size:    1000,
			Enabled: &enable,
		})
		return nodes, err
	}

	seen := make(map[int64]struct{})
	nodes := make([]*node.Node, 0)
	if len(nodeIds) > 0 {
		_, directNodes, err := l.svcCtx.Store.Node().FilterNodeList(l.ctx, &node.FilterNodeParams{
			Page:    0,
			Size:    1000,
			NodeId:  nodeIds,
			Enabled: &enable,
		})
		if err != nil {
			return nil, err
		}
		nodes = addNodes(nodes, seen, directNodes)
	}
	if len(tags) > 0 {
		_, tagNodes, err := l.svcCtx.Store.Node().FilterNodeList(l.ctx, &node.FilterNodeParams{
			Page:    0,
			Size:    1000,
			Tag:     tags,
			Enabled: &enable,
		})
		if err != nil {
			return nil, err
		}
		nodes = addNodes(nodes, seen, tagNodes)
	}
	return nodes, nil
}

// isTrafficExhausted reports whether the subscription has used up its traffic
// quota (Traffic == 0 means unlimited).
func (l *QueryUserSubscribeNodeListLogic) isTrafficExhausted(userSub *user.Subscribe) bool {
	return userSub.Traffic > 0 && userSub.Download+userSub.Upload >= userSub.Traffic
}

func (l *QueryUserSubscribeNodeListLogic) createExpiredServers(userSub *user.Subscribe, expiredGroup *group.NodeGroup, now time.Time) ([]*types.UserSubscribeNodeInfo, error) {
	if expiredGroup == nil || !expiredGroup.AllowsGraceAccess(userSub.ExpireTime, userSub.ExpiredUpload, userSub.ExpiredDownload, now) {
		return nil, xerr.NewErrCode(xerr.SubscribeExpired)
	}

	// 查询过期节点组的节点
	enable := true
	isHidden := false
	_, nodes, err := l.svcCtx.Store.Node().FilterNodeList(l.ctx, &node.FilterNodeParams{
		Page:         0,
		Size:         1000,
		NodeGroupIds: []int64{expiredGroup.Id},
		Enabled:      &enable,
		IsHidden:     &isHidden,
	})
	if err != nil {
		l.Logger.Debugw("expired group node query failed", logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.SubscribeExpired), "subscribe is expired")
	}

	if len(nodes) == 0 {
		l.Logger.Debug("no nodes found in expired group")
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.SubscribeExpired), "subscribe is expired")
	}

	// 5. 查询服务器信息
	var serverMapIds = make(map[int64]*node.Server)
	for _, n := range nodes {
		serverMapIds[n.ServerId] = nil
	}
	var serverIds []int64
	for k := range serverMapIds {
		serverIds = append(serverIds, k)
	}

	servers, err := l.svcCtx.Store.Node().QueryServerList(l.ctx, serverIds)
	if err != nil {
		l.Logger.Debugw("server list query failed", logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.SubscribeExpired), "subscribe is expired")
	}

	for _, s := range servers {
		serverMapIds[s.Id] = s
	}

	// 6. 构建节点列表
	userSubscribeNodes := make([]*types.UserSubscribeNodeInfo, 0, len(nodes))
	for _, n := range nodes {
		server := serverMapIds[n.ServerId]
		if server == nil {
			continue
		}
		credential, err := node.ProtocolCredential(n.Protocol, userSub.UUID)
		if err != nil {
			return nil, err
		}
		userSubscribeNode := &types.UserSubscribeNodeInfo{
			Id:              n.Id,
			Name:            n.Name,
			Uuid:            credential,
			Protocol:        n.Protocol,
			Protocols:       server.Protocols,
			Port:            n.Port,
			Address:         n.Address,
			Tags:            strings.Split(n.Tags, ","),
			Country:         server.Country,
			City:            server.City,
			Latitude:        server.Latitude,
			Longitude:       server.Longitude,
			LongitudeCenter: server.LongitudeCenter,
			LatitudeCenter:  server.LatitudeCenter,
			CreatedAt:       n.CreatedAt.Unix(),
		}
		userSubscribeNodes = append(userSubscribeNodes, userSubscribeNode)
	}

	l.Logger.Infow("expired node group served",
		zap.Int64("user_id", userSub.UserId),
		zap.Int("node_count", len(userSubscribeNodes)),
	)
	return userSubscribeNodes, nil
}

func (l *QueryUserSubscribeNodeListLogic) getAccessibleNodeGroup(nodeGroupId int64, accessType string) *group.NodeGroup {
	if nodeGroupId == 0 {
		return nil
	}

	nodeGroup, err := l.svcCtx.Store.Group().FindNodeGroup(l.ctx, nodeGroupId)
	if err != nil {
		l.Logger.Debugw("node group not found", zap.Int64("node_group_id", nodeGroupId), logging.Err(err))
		return nil
	}

	if !group.IsNodeGroupTypeAccessible(nodeGroup.Type, accessType) {
		return nil
	}

	nodeGroup.Type = group.MustNodeGroupType(nodeGroup.Type)
	return nodeGroup
}
