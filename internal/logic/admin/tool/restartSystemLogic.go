package tool

import (
	"context"

	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"go.uber.org/zap"
)

type RestartSystemLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Restart System
func NewRestartSystemLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RestartSystemLogic {
	return &RestartSystemLogic{
		Logger: logging.Sugar(logging.ModuleServer),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RestartSystemLogic) RestartSystem() error {
	l.Logger.Info("system restart requested")
	go func() {
		if err := l.svcCtx.Restart(); err != nil {
			l.Logger.Debugw("system restart failed", logging.Err(err))
			return
		}
		l.Logger.Info("system restarted")
	}()
	return nil
}
