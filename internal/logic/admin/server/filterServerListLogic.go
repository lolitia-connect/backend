package server

import (
	"context"
	"github.com/perfect-panel/server/ent"
	"time"

	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

type FilterServerListLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewFilterServerListLogic Filter Server List
func NewFilterServerListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FilterServerListLogic {
	return &FilterServerListLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *FilterServerListLogic) FilterServerList(req *types.FilterServerListRequest) (resp *types.FilterServerListResponse, err error) {
	nodeStore := l.svcCtx.Store.Node()
	total, data, err := nodeStore.FilterServerList(l.ctx, &node.FilterParams{
		Page:   req.Page,
		Size:   req.Size,
		Search: req.Search,
	})
	if err != nil {
		l.Logger.Debugw("query database error", zap.Any("err", err.Error()))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "[FilterServerList] Query Database Error")
	}

	list := make([]types.Server, 0)

	for _, datum := range data {
		var server types.Server
		tool.DeepCopy(&server, datum)
		server.UpdatePending = datum.UpdateNonce != ""
		server.LastUpdateStatus = datum.LastUpdateStatus
		server.LastUpdateVersion = datum.LastUpdateVersion
		server.LastUpdateError = datum.LastUpdateError
		if datum.LastUpdateAt != nil {
			server.LastUpdateAt = datum.LastUpdateAt.UnixMilli()
		}

		// handler protocols
		var protocols []types.Protocol
		dst, err := datum.UnmarshalProtocols()
		if err != nil {
			l.Logger.Errorw("unmarshal protocols error", zap.String("err", err.Error()))
			continue
		}
		tool.DeepCopy(&protocols, dst)
		server.Protocols = protocols

		nodeStatus, err := nodeStore.StatusCache(l.ctx, datum.Id)
		if err != nil {
			if !errors.Is(err, redis.Nil) {
				l.Logger.Debugw("get node status error", zap.Any("err", err.Error()), zap.Any("node_id", datum.Id))
			}
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "GetNodeStatus Error")
		}
		server.Status = types.ServerStatus{
			Mem:    nodeStatus.Mem,
			Cpu:    nodeStatus.Cpu,
			Disk:   nodeStatus.Disk,
			Online: l.handlerServerStatus(datum.Id, protocols),
			Status: l.handlerServerStaus(datum.LastReportedAt),
		}
		list = append(list, server)
	}

	return &types.FilterServerListResponse{
		List:  list,
		Total: total,
	}, nil
}

func (l *FilterServerListLogic) handlerServerStatus(id int64, protocols []types.Protocol) []types.ServerOnlineUser {
	result := make([]types.ServerOnlineUser, 0)
	nodeStore := l.svcCtx.Store.Node()
	userStore := l.svcCtx.Store.User()

	for _, protocol := range protocols {
		// query online user
		data, err := nodeStore.OnlineUserSubscribe(l.ctx, id, protocol.Type+":"+protocol.Id)
		if err != nil {
			if !errors.Is(err, redis.Nil) {
				l.Logger.Errorw("online user subscribe error", zap.Any("err", err.Error()), zap.Any("node_id", id), zap.Any("protocol", protocol.Id))
			}
			continue
		}
		if len(data) > 0 {
			for sub, online := range data {
				var ips []types.ServerOnlineIP
				for _, ip := range online {
					ips = append(ips, types.ServerOnlineIP{
						IP:       ip,
						Protocol: protocol.Type,
					})
				}

				result = append(result, types.ServerOnlineUser{
					IP:          ips,
					SubscribeId: sub,
				})
			}
		}
	}
	// merge same subscribe
	var mapResult = make(map[int64]types.ServerOnlineUser)
	for _, item := range result {
		if exist, ok := mapResult[item.SubscribeId]; ok {
			// merge
			exist.Traffic += item.Traffic
			exist.IP = append(exist.IP, item.IP...)
			mapResult[item.SubscribeId] = exist
		} else {
			// get subscribe info
			info, err := userStore.FindOneUserSubscribe(l.ctx, item.SubscribeId)
			if err != nil {
				if !ent.IsNotFound(err) {
					l.Logger.Errorw("find one subscribe error", zap.Any("err", err.Error()), zap.Any("subscribe_id", item.SubscribeId))
				}
				continue
			}
			data := types.ServerOnlineUser{
				IP:          item.IP,
				UserId:      info.UserId,
				Subscribe:   "",
				SubscribeId: item.SubscribeId,
				Traffic:     info.Download + info.Upload,
				ExpiredAt:   info.ExpireTime.UnixMilli(),
			}
			if info.Subscribe != nil {
				data.Subscribe = info.Subscribe.Name
			}
			// add new
			mapResult[item.SubscribeId] = data
		}
	}
	// convert map to slice
	result = make([]types.ServerOnlineUser, 0, len(mapResult))
	for _, item := range mapResult {
		result = append(result, item)
	}
	return result
}

func (l *FilterServerListLogic) handlerServerStaus(last *time.Time) string {
	if last == nil {
		return "offline"
	}
	if time.Since(*last) > time.Minute*5 {
		return "offline"
	}
	if time.Since(*last) > time.Minute*3 {
		return "warning"
	}
	return "online"

}
