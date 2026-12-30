package server

import (
	"context"
	"io"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/perfect-panel/server/internal/logic/nodeconfig"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"go.uber.org/zap"
)

func setServerSSEBody(ctx *app.RequestContext) *io.PipeWriter {
	reader, writer := io.Pipe()
	ctx.Header("Cache-Control", "no-store, no-transform")
	ctx.Header("X-Accel-Buffering", "no")
	ctx.Response.Header.SetContentType("text/event-stream; charset=utf-8")
	ctx.SetBodyStream(reader, -1)
	return writer
}

type serverHeartbeat struct {
	*time.Ticker
	interval time.Duration
}

func startServerHeartbeat(ctx context.Context, svcCtx *svc.ServiceContext, serverID int64) *serverHeartbeat {
	interval := readServerHeartbeatInterval(ctx, svcCtx, serverID, time.Duration(nodeconfig.DefaultSSEHeartbeatInterval)*time.Second)
	return &serverHeartbeat{Ticker: time.NewTicker(interval), interval: interval}
}

func (h *serverHeartbeat) refresh(ctx context.Context, svcCtx *svc.ServiceContext, serverID int64, output io.Writer) error {
	interval := readServerHeartbeatInterval(ctx, svcCtx, serverID, h.interval)
	if interval == h.interval {
		return nil
	}
	h.interval = interval
	h.Reset(interval)
	return writeServerHeartbeat(output)
}

func readServerHeartbeatInterval(ctx context.Context, svcCtx *svc.ServiceContext, serverID int64, fallback time.Duration) time.Duration {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	seconds, err := nodeconfig.ResolveSSEHeartbeatInterval(ctx, svcCtx.Store, serverID)
	if err != nil {
		logging.Sugar(logging.ModuleServer).Debugw("read server sse heartbeat interval skipped", zap.Int64("server_id", serverID), logging.Err(err))
		return fallback
	}
	return time.Duration(seconds) * time.Second
}

func writeServerHeartbeat(output io.Writer) error {
	_, err := io.WriteString(output, ": keep-alive\n\n")
	return err
}
