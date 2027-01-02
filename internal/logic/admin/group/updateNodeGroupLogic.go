package group

import (
	"context"
	"errors"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/group"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"go.uber.org/zap"
)

type UpdateNodeGroupLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateNodeGroupLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateNodeGroupLogic {
	return &UpdateNodeGroupLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UpdateNodeGroupLogic) UpdateNodeGroup(req *types.UpdateNodeGroupRequest) error {
	// 检查节点组是否存在
	nodeGroup, err := l.svcCtx.Store.Group().FindNodeGroup(l.ctx, req.Id)
	if err != nil {
		if ent.IsNotFound(err) {
			return errors.New("node group not found")
		}
		zap.S().Debugw("node group lookup failed", zap.Int64("node_group_id", req.Id), logging.Err(err))
		return err
	}

	wasExpiredGroup := nodeGroup.IsExpiredGroup != nil && *nodeGroup.IsExpiredGroup
	// 验证:系统中只能有一个过期节点组
	if req.IsExpiredGroup != nil && *req.IsExpiredGroup {
		count, err := l.svcCtx.Store.Group().CountExpiredNodeGroups(l.ctx, req.Id)
		if err != nil {
			zap.S().Debugw("expired node group count failed", zap.Int64("node_group_id", req.Id), logging.Err(err))
			return err
		}
		if count > 0 {
			return errors.New("system already has an expired node group, cannot create multiple")
		}

		// 验证:被订阅商品设置为默认节点组的不能设置为过期节点组
		subscribeCount, err := l.svcCtx.Store.Subscribe().CountByDefaultNodeGroup(l.ctx, req.Id)
		if err != nil {
			zap.S().Debugw("default node group usage count failed", zap.Int64("node_group_id", req.Id), logging.Err(err))
			return err
		}
		if subscribeCount > 0 {
			return errors.New("this node group is used as default node group in subscription products, cannot set as expired group")
		}
	}

	if req.Name != "" {
		nodeGroup.Name = req.Name
	}
	if req.Description != "" {
		nodeGroup.Description = req.Description
	}
	if req.Type != "" {
		nodeGroupType, err := group.ResolveNodeGroupType(req.Type)
		if err != nil {
			return err
		}
		nodeGroup.Type = nodeGroupType
	}
	if req.Sort != nil {
		nodeGroup.Sort = *req.Sort
	}
	if req.ForCalculation != nil {
		nodeGroup.ForCalculation = req.ForCalculation
	}
	if req.IsExpiredGroup != nil {
		nodeGroup.IsExpiredGroup = req.IsExpiredGroup
		// 过期节点组不参与分组计算
		if *req.IsExpiredGroup {
			forCalculation := false
			nodeGroup.ForCalculation = &forCalculation
		}
	}
	if req.ExpiredDaysLimit != nil {
		nodeGroup.ExpiredDaysLimit = *req.ExpiredDaysLimit
	}
	if req.MaxTrafficGBExpired != nil {
		nodeGroup.MaxTrafficGBExpired = req.MaxTrafficGBExpired
	}
	if req.SpeedLimit != nil {
		nodeGroup.SpeedLimit = *req.SpeedLimit
	}

	// 获取新的流量区间值
	newMinTraffic := nodeGroup.MinTrafficGB
	newMaxTraffic := nodeGroup.MaxTrafficGB
	if req.MinTrafficGB != nil {
		newMinTraffic = req.MinTrafficGB
		nodeGroup.MinTrafficGB = req.MinTrafficGB
	}
	if req.MaxTrafficGB != nil {
		newMaxTraffic = req.MaxTrafficGB
		nodeGroup.MaxTrafficGB = req.MaxTrafficGB
	}

	// 校验流量区间
	if err := l.validateTrafficRange(int(req.Id), newMinTraffic, newMaxTraffic); err != nil {
		return err
	}

	// 执行更新
	if err := l.svcCtx.Store.Group().UpdateNodeGroup(l.ctx, nodeGroup); err != nil {
		zap.S().Debugw("node group update failed", zap.Int64("node_group_id", req.Id), logging.Err(err))
		return err
	}

	if wasExpiredGroup || (nodeGroup.IsExpiredGroup != nil && *nodeGroup.IsExpiredGroup) {
		if err := l.svcCtx.Store.Node().InvalidateNodeGroupServers(l.ctx, nodeGroup.Id); err != nil {
			return err
		}
	}
	zap.S().Infow("node group updated", zap.Int64("node_group_id", req.Id))
	return nil
}

// validateTrafficRange 校验流量区间：不能重叠、不能留空档、最小值不能大于最大值
func (l *UpdateNodeGroupLogic) validateTrafficRange(currentNodeGroupId int, newMin, newMax *int64) error {
	// 处理指针值
	minVal := int64(0)
	maxVal := int64(0)
	if newMin != nil {
		minVal = *newMin
	}
	if newMax != nil {
		maxVal = *newMax
	}

	// 检查最小值是否大于最大值
	if minVal > maxVal {
		return errors.New("minimum traffic cannot exceed maximum traffic")
	}

	// 如果两个值都为0，表示不参与流量分组，不需要校验
	if minVal == 0 && maxVal == 0 {
		return nil
	}

	// 查询所有其他设置了流量区间的节点组
	otherGroups, err := l.svcCtx.Store.Group().QueryTrafficRangeNodeGroups(l.ctx, int64(currentNodeGroupId))
	if err != nil {
		zap.S().Debugw("traffic range node group query failed", logging.Err(err))
		return err
	}

	// 检查是否有重叠
	for _, other := range otherGroups {
		otherMin := int64(0)
		otherMax := int64(0)
		if other.MinTrafficGB != nil {
			otherMin = *other.MinTrafficGB
		}
		if other.MaxTrafficGB != nil {
			otherMax = *other.MaxTrafficGB
		}

		// 如果对方也没设置区间，跳过
		if otherMin == 0 && otherMax == 0 {
			continue
		}

		// 检查是否有重叠: 如果两个区间相交，就是重叠
		// 不重叠的条件是: newMax <= otherMin OR newMin >= otherMax
		if !(maxVal <= otherMin || minVal >= otherMax) {
			return errors.New("traffic range overlaps with another node group")
		}
	}

	return nil
}
