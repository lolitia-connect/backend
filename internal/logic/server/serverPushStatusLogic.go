package server

import (
	"context"
	"errors"
	"time"

	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"go.uber.org/zap"
)

type ServerPushStatusLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewServerPushStatusLogic Push server status
func NewServerPushStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ServerPushStatusLogic {
	return &ServerPushStatusLogic{
		Logger: logging.Sugar(logging.ModuleServer),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ServerPushStatusLogic) ServerPushStatus(req *types.ServerPushStatusRequest) error {
	now := time.Now().UTC()
	sampledAt := req.UpdatedAt
	if sampledAt <= 0 {
		// A legacy report can omit its sample time. Reserve zero for cache misses.
		sampledAt = now.UnixMilli()
	}
	err := l.svcCtx.Store.Node().UpdateStatusCache(l.ctx, req.ServerId, &node.Status{
		Cpu:       req.Cpu,
		Mem:       req.Mem,
		Disk:      req.Disk,
		Version:   req.Version,
		Uptime:    req.Uptime,
		UpdatedAt: sampledAt,
	})
	if err != nil {
		return errors.New("update node status failed")
	}

	// Liveness uses panel receipt time, independent of the node clock.
	if err := l.svcCtx.Store.Node().UpdateServerLastReportedAt(l.ctx, req.ServerId, now); err != nil {
		l.Logger.Errorw("update server last reported at failed", zap.Int64("server_id", req.ServerId), logging.Err(err))
	}

	if req.CertPinSHA256 != "" {
		certPinChanged, err := l.svcCtx.Store.Node().ApplyReportedCertPin(l.ctx, req.ServerId, req.Protocol, req.CertPinSHA256)
		if err != nil {
			l.Logger.Errorw("apply reported cert pin failed", zap.Int64("server_id", req.ServerId), logging.Err(err))
		} else if certPinChanged {
			if err := l.svcCtx.Store.Node().ClearServerCache(l.ctx, req.ServerId); err != nil {
				l.Logger.Debugw("clear server cache failed", zap.Int64("server_id", req.ServerId), logging.Err(err))
			}
		}
	}

	return nil
}
