package server

import (
	"context"
	"time"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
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
		Logger: logging.Sugar(logging.ModuleServer),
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
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "query servers: %v", err)
	}

	list := make([]types.Server, 0, len(data))
	for _, datum := range data {
		protocols, err := datum.UnmarshalProtocols()
		if err != nil {
			l.Logger.Errorw("decode server protocols failed", zap.Int64("server_id", datum.Id), logging.Err(err))
			continue
		}
		server, err := serverResponse(l.ctx, l.svcCtx, datum, protocols)
		if err != nil {
			return nil, err
		}
		list = append(list, *server)
	}

	return &types.FilterServerListResponse{
		List:  list,
		Total: total,
	}, nil
}

func serverResponse(ctx context.Context, svcCtx *svc.ServiceContext, data *node.Server, protocols []node.Protocol) (*types.Server, error) {
	load, err := svcCtx.Store.Node().StatusCache(ctx, data.Id)
	if err != nil {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "get server status: %v", err)
	}
	updatePending := data.HasPendingUpdate(time.Now().UTC())
	updateStatus := data.LastUpdateStatus
	if data.UpdateNonce != "" && !updatePending {
		updateStatus = node.ServerUpdateStatusTimedOut
	}
	server := &types.Server{
		Id:                data.Id,
		Name:              data.Name,
		Country:           data.Country,
		City:              data.City,
		Address:           data.Address,
		Sort:              data.Sort,
		LastReportedAt:    tool.UnixMilliPtr(data.LastReportedAt),
		UpdatePending:     updatePending,
		LastUpdateAt:      tool.UnixMilliPtr(data.LastUpdateAt),
		LastUpdateStatus:  updateStatus,
		LastUpdateVersion: data.LastUpdateVersion,
		LastUpdateError:   data.LastUpdateError,
		CreatedAt:         tool.UnixMilli(data.CreatedAt),
		UpdatedAt:         tool.UnixMilli(data.UpdatedAt),
		Status: types.ServerStatus{
			Mem:       load.Mem,
			Cpu:       load.Cpu,
			Disk:      load.Disk,
			Version:   load.Version,
			Uptime:    load.Uptime,
			UpdatedAt: load.UpdatedAt,
			Online:    serverOnlineUsers(ctx, svcCtx, data.Id, protocols),
			Status:    serverHealth(data.LastReportedAt),
		},
	}
	tool.DeepCopy(&server.Protocols, protocols)
	return server, nil
}

func serverOnlineUsers(ctx context.Context, svcCtx *svc.ServiceContext, id int64, protocols []node.Protocol) []types.ServerOnlineUser {
	result := make([]types.ServerOnlineUser, 0)
	nodeStore := svcCtx.Store.Node()
	userStore := svcCtx.Store.User()
	logger := logging.Sugar(logging.ModuleServer)

	for _, protocol := range protocols {
		// query online user
		data, err := nodeStore.OnlineUserSubscribe(ctx, id, protocol.Type+":"+protocol.Id)
		if err != nil {
			if !errors.Is(err, redis.Nil) {
				logger.Errorw("query online subscriptions failed", zap.Int64("server_id", id), zap.String("protocol_id", protocol.Id), logging.Err(err))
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
			info, err := userStore.FindOneUserSubscribe(ctx, item.SubscribeId)
			if err != nil {
				if !ent.IsNotFound(err) {
					logger.Errorw("find subscription failed", zap.Int64("subscribe_id", item.SubscribeId), logging.Err(err))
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

func serverHealth(last *time.Time) string {
	if last == nil || time.Since(*last) > 5*time.Minute {
		return "offline"
	}
	if time.Since(*last) > 3*time.Minute {
		return "warning"
	}
	return "online"
}
