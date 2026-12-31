package server

import (
	"context"
	"strconv"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/perfect-panel/server/internal/logic/alyraack"
	"github.com/perfect-panel/server/internal/logic/server"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
)

// Push server status
func ServerPushStatusHandler(svcCtx *svc.ServiceContext) app.HandlerFunc {
	return func(c context.Context, ctx *app.RequestContext) {
		req := types.ServerPushStatusRequest{}
		if err := bindServerStatusRequest(ctx, &req); err != nil {
			writeParamError(ctx, err)
			return
		}
		commonReq, err := serverCommonRequest(ctx)
		if err != nil {
			writeParamError(ctx, err)
			return
		}
		req.ServerCommon = commonReq
		req.CertPinSHA256 = string(ctx.GetHeader(certificateSHA256Header))
		if version := strings.TrimSpace(string(ctx.GetHeader("X-Node-Version"))); len(version) <= 128 {
			req.Version = version
		}
		if uptime, err := strconv.ParseUint(string(ctx.GetHeader("X-Node-Uptime")), 10, 64); err == nil {
			req.Uptime = uptime
		}
		if validateErr := svcCtx.Validate(&req); validateErr != nil {
			writeParamError(ctx, validateErr)
			return
		}

		l := server.NewServerPushStatusLogic(c, svcCtx)
		err = l.ServerPushStatus(&req)
		if err == nil && svcCtx.Redis != nil {
			if supportsAlyra(ctx) {
				err = alyraack.Record(c, svcCtx.Redis, req.ServerId, req.Protocol, req.ProtocolId, req.AlyraServices, req.AlyraRevision)
			} else {
				alyraack.Forget(c, svcCtx.Redis, req.ServerId, req.Protocol, req.ProtocolId)
			}
		}
		if err != nil {
			ctx.Error(err)
		}
		writeServerReportResult(ctx, err)
	}
}
