package server

import (
	"context"

	"github.com/perfect-panel/server/internal/logic/nodeconfig"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type GetServerNodeConfigLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetServerNodeConfigLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetServerNodeConfigLogic {
	return &GetServerNodeConfigLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetServerNodeConfigLogic) GetServerNodeConfig(req *types.GetServerNodeConfigRequest) (*types.GetServerNodeConfigResponse, error) {
	nodeStore := l.svcCtx.Store.Node()
	if _, err := nodeStore.FindOneServer(l.ctx, req.ServerID); err != nil {
		l.Logger.Debugw("find one server error", zap.String("err", err.Error()))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find server error: %v", err)
	}

	override, err := nodeStore.FindServerConfigOverride(l.ctx, req.ServerID)
	if err != nil {
		l.Logger.Debugw("find server config override error", zap.String("err", err.Error()))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find server node config error: %v", err)
	}

	global := nodeconfig.GlobalValues(l.svcCtx.Config.Node)
	global.SSEHeartbeatInterval, err = nodeconfig.GlobalSSEHeartbeatInterval(l.ctx, l.svcCtx.Store.System())
	if err != nil {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "get global sse heartbeat interval: %v", err)
	}
	effective := nodeconfig.CloneValues(global)
	if err := nodeconfig.ApplyOverride(&effective, override); err != nil {
		l.Logger.Debugw("apply override error", zap.String("err", err.Error()))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.ERROR), "apply server node config override error: %v", err)
	}
	overrideResp, err := nodeconfig.OverrideResponse(override)
	if err != nil {
		l.Logger.Debugw("override response error", zap.String("err", err.Error()))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.ERROR), "parse server node config override error: %v", err)
	}

	return &types.GetServerNodeConfigResponse{
		Global:    global,
		Override:  overrideResp,
		Effective: effective,
	}, nil
}
