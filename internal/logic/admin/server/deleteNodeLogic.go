package server

import (
	"context"

	alyraLogic "github.com/perfect-panel/server/internal/logic/admin/alyra"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type DeleteNodeLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewDeleteNodeLogic Delete Node
func NewDeleteNodeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteNodeLogic {
	return &DeleteNodeLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *DeleteNodeLogic) DeleteNode(req *types.DeleteNodeRequest) error {
	nodeStore := l.svcCtx.Store.Node()
	data, err := nodeStore.FindOneNode(l.ctx, req.Id)
	if err != nil {
		l.Logger.Debugw("query database error", zap.Any("err", err.Error()))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "[DeleteNode] Query Database Error")
	}

	if err := alyraLogic.NewLogic(l.ctx, l.svcCtx).DeleteForwardForNode(req.Id); err != nil {
		l.Logger.Debugw("delete Alyra forward error", zap.Any("err", err.Error()))
		return xerr.NewErrMsg(err.Error())
	}

	err = nodeStore.DeleteNode(l.ctx, req.Id)
	if err != nil {
		l.Logger.Debugw("delete database error", zap.Any("err", err.Error()))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseDeletedError), "[DeleteNode] Delete Database Error")
	}

	return nodeStore.ClearServerCache(l.ctx, data.ServerId)
}
