package server

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/perfect-panel/server/internal/logic/server"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/tool"
	"go.uber.org/zap"
)

// QueryServerProtocolConfigHandler Get Server Protocol Config
func QueryServerProtocolConfigHandler(svcCtx *svc.ServiceContext) app.HandlerFunc {
	return func(c context.Context, ctx *app.RequestContext) {
		ctx.Header("Vary", "Accept")
		acceptsProtobuf := acceptsProtobuf(ctx)
		serverID, err := strconv.ParseInt(ctx.Param("server_id"), 10, 64)
		if err != nil {
			zap.S().Debugw("server protocol config param invalid",
				zap.String("server_id_param", ctx.Param("server_id")),
				logging.Err(err),
			)
			writeServerText(ctx, consts.StatusBadRequest, "Invalid Params")
			ctx.Abort()
			return
		}
		req := types.QueryServerConfigRequest{
			ServerID:  serverID,
			SecretKey: ctx.Query("secret_key"),
			Protocols: queryValues(ctx, "protocols", "protocols[]"),
		}
		if !tool.SecretMatches(req.SecretKey, svcCtx.Config.Node.NodeSecret) {
			writeServerText(ctx, consts.StatusUnauthorized, "Unauthorized")
			ctx.Abort()
			return
		}

		resp, err := server.QueryServerDownlinkConfig(c, svcCtx, &req)
		if err != nil {
			writeServerReportResult(ctx, err)
			return
		}
		if requiresAlyra(resp) && (acceptsProtobuf || !supportsAlyra(ctx)) {
			ctx.SetStatusCode(consts.StatusNotAcceptable)
			return
		}
		if acceptsProtobuf {
			message, err := queryServerProtocolConfigResponseToProtobuf(resp)
			if err != nil {
				writeServerReportResult(ctx, err)
				return
			}
			if err := writeServerProtobufWithETag(ctx, message, string(ctx.GetHeader("If-None-Match"))); err != nil {
				writeServerReportResult(ctx, err)
			}
			return
		}
		body, err := json.Marshal(resp)
		if err != nil {
			writeHTTPResult(ctx, nil, err)
			return
		}
		etag := tool.GenerateETag(body)
		ctx.Header("ETag", etag)
		if string(ctx.GetHeader("If-None-Match")) == etag {
			ctx.SetStatusCode(consts.StatusNotModified)
			return
		}
		writeHTTPResult(ctx, resp, nil)
	}
}
