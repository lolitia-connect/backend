package server

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
	"go.uber.org/zap"
)

type RequestServerUpdateLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRequestServerUpdateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RequestServerUpdateLogic {
	return &RequestServerUpdateLogic{Logger: zap.S(), ctx: ctx, svcCtx: svcCtx}
}

func (l *RequestServerUpdateLogic) RequestServerUpdate(req *types.RequestServerUpdateRequest) error {
	err := l.svcCtx.Store.Node().QueueServerUpdate(l.ctx, req.Id, uuid.NewString(), "latest", time.Now().UTC())
	if err == nil {
		return nil
	}
	if ent.IsNotFound(err) {
		return xerr.NewErrCode(xerr.NodeNotExist)
	}
	if errors.Is(err, node.ErrServerUpdatePending) {
		return xerr.NewErrCodeMsg(409, "UPDATE_IN_PROGRESS")
	}
	if errors.Is(err, node.ErrServerUpdateChanged) {
		return xerr.NewErrCodeMsg(409, "UPDATE_COMMAND_CHANGED")
	}
	l.Logger.Errorw("queue node update failed", zap.Int64("server_id", req.Id), zap.Error(err))
	return xerr.NewErrCode(xerr.DatabaseUpdateError)
}
