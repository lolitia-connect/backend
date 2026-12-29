package server

import (
	"context"
	"time"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
	pkgerrors "github.com/pkg/errors"
)

type NodeUpdateLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewNodeUpdateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *NodeUpdateLogic {
	return &NodeUpdateLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *NodeUpdateLogic) GetCommand(serverID int64) (*node.ServerUpdateCommand, error) {
	command, err := l.svcCtx.Store.Node().GetServerUpdateCommand(l.ctx, serverID)
	if ent.IsNotFound(err) {
		return nil, xerr.NewErrCode(xerr.NodeNotExist)
	}
	if err != nil {
		return nil, pkgerrors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "get node update command: %v", err)
	}
	return command, nil
}

func (l *NodeUpdateLogic) Report(serverID int64, req *types.ServerUpdateReportRequest) error {
	updated, err := l.svcCtx.Store.Node().CompleteServerUpdate(l.ctx, serverID, req.Nonce, req.Status, req.Version, req.Error, time.Now().UTC())
	if ent.IsNotFound(err) {
		return xerr.NewErrCode(xerr.NodeNotExist)
	}
	if err != nil {
		return pkgerrors.Wrapf(xerr.NewErrCode(xerr.DatabaseUpdateError), "save node update result: %v", err)
	}
	if !updated {
		return xerr.NewErrCodeMsg(409, "UPDATE_COMMAND_CHANGED")
	}
	return nil
}
