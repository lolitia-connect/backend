package server

import (
	"context"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/perfect-panel/server/internal/logic/server"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
)

func GetServerUpdateCommandHandler(svcCtx *svc.ServiceContext) app.HandlerFunc {
	return func(c context.Context, ctx *app.RequestContext) {
		serverID, err := strconv.ParseInt(string(ctx.QueryArgs().Peek("server_id")), 10, 64)
		if err != nil || serverID <= 0 {
			writeHTTPResult(ctx, nil, xerr.NewErrCode(xerr.InvalidParams))
			return
		}
		command, err := server.NewNodeUpdateLogic(c, svcCtx).GetCommand(serverID)
		writeHTTPResult(ctx, command, err)
	}
}

func ReportServerUpdateStatusHandler(svcCtx *svc.ServiceContext) app.HandlerFunc {
	return func(c context.Context, ctx *app.RequestContext) {
		serverID, err := strconv.ParseInt(string(ctx.QueryArgs().Peek("server_id")), 10, 64)
		if err != nil || serverID <= 0 {
			writeHTTPResult(ctx, nil, xerr.NewErrCode(xerr.InvalidParams))
			return
		}
		var req types.ServerUpdateReportRequest
		if err := ctx.BindJSON(&req); err != nil {
			writeHTTPResult(ctx, nil, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			writeHTTPResult(ctx, nil, err)
			return
		}
		writeHTTPResult(ctx, nil, server.NewNodeUpdateLogic(c, svcCtx).Report(serverID, &req))
	}
}
