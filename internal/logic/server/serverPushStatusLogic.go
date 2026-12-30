package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/xerr"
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
	nodeStore := l.svcCtx.Store.Node()
	exists, err := nodeStore.ServerExists(l.ctx, req.ServerId)
	if err != nil {
		return fmt.Errorf("check server %d for status report: %w", req.ServerId, err)
	}
	if !exists {
		return xerr.NewErrCode(xerr.NodeNotExist)
	}

	sampledAt := req.UpdatedAt
	if sampledAt <= 0 {
		// A legacy report can omit its sample time. Reserve zero for cache misses.
		sampledAt = now.UnixMilli()
	}
	if err := nodeStore.UpdateStatusCache(l.ctx, req.ServerId, &node.Status{
		Cpu:       req.Cpu,
		Mem:       req.Mem,
		Disk:      req.Disk,
		Version:   req.Version,
		Uptime:    req.Uptime,
		UpdatedAt: sampledAt,
	}); err != nil {
		return errors.New("update node status failed")
	}

	// Liveness uses panel receipt time, independent of the node clock.
	if err := nodeStore.UpdateServerLastReportedAt(l.ctx, req.ServerId, now); ent.IsNotFound(err) {
		return l.rejectDeletedStatusReport(nodeStore, req.ServerId)
	} else if err != nil {
		l.Logger.Errorw("update server last reported at failed", zap.Int64("server_id", req.ServerId), logging.Err(err))
	}

	if req.CertPinSHA256 != "" {
		certPinChanged, err := nodeStore.ApplyReportedCertPin(l.ctx, req.ServerId, req.Protocol, req.CertPinSHA256)
		if ent.IsNotFound(err) {
			return l.rejectDeletedStatusReport(nodeStore, req.ServerId)
		}
		if err != nil {
			l.Logger.Errorw("apply reported cert pin failed", zap.Int64("server_id", req.ServerId), logging.Err(err))
		} else if certPinChanged {
			if err := nodeStore.ClearServerCache(l.ctx, req.ServerId); err != nil {
				l.Logger.Debugw("clear server cache failed", zap.Int64("server_id", req.ServerId), logging.Err(err))
			}
		}
	}

	return nil
}

func (l *ServerPushStatusLogic) rejectDeletedStatusReport(nodeStore node.Model, serverID int64) error {
	if err := nodeStore.DeleteStatusCache(l.ctx, serverID); err != nil {
		l.Logger.Errorw("clear deleted server status cache failed", zap.Int64("server_id", serverID), logging.Err(err))
	}
	return xerr.NewErrCode(xerr.NodeNotExist)
}
