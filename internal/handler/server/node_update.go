package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"ariga.io/entcache"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/perfect-panel/server/internal/logic/server"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

const (
	serverUpdateHeartbeatInterval = 20 * time.Second
	serverUpdateCatchupInterval   = time.Minute
	serverUpdateResubscribeEvery  = 5 * time.Second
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

func StreamServerUpdateEventsHandler(svcCtx *svc.ServiceContext) app.HandlerFunc {
	return func(c context.Context, ctx *app.RequestContext) {
		serverID, err := strconv.ParseInt(string(ctx.QueryArgs().Peek("server_id")), 10, 64)
		if err != nil || serverID <= 0 {
			writeHTTPResult(ctx, nil, xerr.NewErrCode(xerr.InvalidParams))
			return
		}

		c = entcache.Skip(c)
		logic := server.NewNodeUpdateLogic(c, svcCtx)
		pubsub, messages := subscribeServerUpdateEvents(c, svcCtx.Redis, serverID)
		command, err := logic.GetCommand(serverID)
		if err != nil {
			if pubsub != nil {
				_ = pubsub.Close()
			}
			writeHTTPResult(ctx, nil, err)
			return
		}

		reader, output := io.Pipe()
		ctx.Response.Header.Set("X-Accel-Buffering", "no")
		ctx.Response.Header.SetContentType("text/event-stream; charset=utf-8")
		ctx.SetBodyStream(reader, -1)
		go serveServerUpdateEventStream(c, output, svcCtx.Redis, pubsub, messages, logic, serverID, command)
	}
}

func subscribeServerUpdateEvents(ctx context.Context, client *redis.Client, serverID int64) (*redis.PubSub, <-chan *redis.Message) {
	if client == nil {
		return nil, nil
	}
	pubsub := client.Subscribe(ctx, node.ServerUpdateChannel(serverID))
	confirmCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := pubsub.Receive(confirmCtx); err != nil {
		logging.Sugar(logging.ModuleServer).Debugw("subscribe to node update events failed", zap.Int64("server_id", serverID), logging.Err(err))
		_ = pubsub.Close()
		return nil, nil
	}
	return pubsub, pubsub.Channel()
}

func serveServerUpdateEventStream(ctx context.Context, output *io.PipeWriter, client *redis.Client, pubsub *redis.PubSub, messages <-chan *redis.Message, logic *server.NodeUpdateLogic, serverID int64, command *node.ServerUpdateCommand) {
	defer output.Close()
	defer func() {
		if pubsub != nil {
			_ = pubsub.Close()
		}
	}()
	if _, err := io.WriteString(output, ": keep-alive\n\n"); err != nil {
		return
	}
	lastNonce := ""
	if command != nil {
		lastNonce = command.Nonce
		if err := writeServerUpdateJSON(output, command); err != nil {
			return
		}
	}

	heartbeat := time.NewTicker(serverUpdateHeartbeatInterval)
	defer heartbeat.Stop()
	catchup := time.NewTicker(serverUpdateCatchupInterval)
	defer catchup.Stop()
	resubscribe := time.NewTicker(serverUpdateResubscribeEvery)
	defer resubscribe.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case message, ok := <-messages:
			if !ok {
				messages = nil
				if pubsub != nil {
					_ = pubsub.Close()
					pubsub = nil
				}
				continue
			}
			if message.Payload != "update" {
				continue
			}
			var err error
			lastNonce, err = publishCurrentServerUpdate(output, logic, serverID, lastNonce)
			if err != nil {
				return
			}
		case <-catchup.C:
			var err error
			lastNonce, err = publishCurrentServerUpdate(output, logic, serverID, lastNonce)
			if err != nil {
				return
			}
		case <-heartbeat.C:
			if _, err := io.WriteString(output, ": keep-alive\n\n"); err != nil {
				return
			}
		case <-resubscribe.C:
			if messages == nil {
				pubsub, messages = subscribeServerUpdateEvents(ctx, client, serverID)
			}
		}
	}
}

func publishCurrentServerUpdate(output *io.PipeWriter, logic *server.NodeUpdateLogic, serverID int64, lastNonce string) (string, error) {
	command, err := logic.GetCommand(serverID)
	if err != nil {
		logging.Sugar(logging.ModuleServer).Debugw("read node update command skipped", zap.Int64("server_id", serverID), logging.Err(err))
		return lastNonce, nil
	}
	if command == nil || command.Nonce == lastNonce {
		return lastNonce, nil
	}
	return command.Nonce, writeServerUpdateJSON(output, command)
}

func writeServerUpdateJSON(output io.Writer, command *node.ServerUpdateCommand) error {
	data, err := json.Marshal(command)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "event: server.update\ndata: %s\n\n", data)
	return err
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
