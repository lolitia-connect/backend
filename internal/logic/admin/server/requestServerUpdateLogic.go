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
	pkgerrors "github.com/pkg/errors"
)

type RequestServerUpdateLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRequestServerUpdateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RequestServerUpdateLogic {
	return &RequestServerUpdateLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *RequestServerUpdateLogic) RequestServerUpdate(req *types.RequestServerUpdateRequest) error {
	err := l.svcCtx.Store.Node().QueueServerUpdate(l.ctx, req.Id, uuid.NewString(), "latest", time.Now().UTC())
	if err == nil {
		if l.svcCtx.Redis != nil {
			publishCtx, cancel := context.WithTimeout(l.ctx, 500*time.Millisecond)
			node.PublishServerDownlink(publishCtx, l.svcCtx.Redis, req.Id, "update")
			cancel()
		}
		return nil
	}
	if ent.IsNotFound(err) {
		return xerr.NewErrCode(xerr.NodeNotExist)
	}
	if errors.Is(err, node.ErrServerUpdatePending) {
		return xerr.NewErrCodeMsg(409, "A server update is already in progress")
	}
	if errors.Is(err, node.ErrServerUpdateChanged) {
		return xerr.NewErrCodeMsg(409, "The server update request has changed. Refresh the server list and try again")
	}
	return pkgerrors.Wrapf(xerr.NewErrCode(xerr.DatabaseUpdateError), "queue node update failed: %v", err)
}
