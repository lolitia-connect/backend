package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"ariga.io/entcache"
	"github.com/cloudwego/hertz/pkg/app"
	serverlogic "github.com/perfect-panel/server/internal/logic/server"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

type serverDownlinkSnapshot struct {
	Config *types.QueryServerConfigResponse `json:"config"`
	Users  map[string][]types.ServerUser    `json:"users"`
	Alive  map[string]map[int64]int64       `json:"alive"`
}

type serverDownlinkEvent struct {
	Type       string                  `json:"type"`
	Snapshot   *serverDownlinkSnapshot `json:"snapshot,omitempty"`
	Protocol   string                  `json:"protocol,omitempty"`
	ProtocolID string                  `json:"protocol_id,omitempty"`
	Alive      map[int64]int64         `json:"alive,omitempty"`
	Nonce      string                  `json:"nonce,omitempty"`
	Version    string                  `json:"version,omitempty"`
}

func supportsAlyra(ctx *app.RequestContext) bool {
	return string(ctx.GetHeader("X-Node-Alyra-Ingress")) == "1"
}

func requiresAlyra(config *types.QueryServerConfigResponse) bool {
	for _, p := range config.Protocols {
		if p.AlyraIngress != nil {
			return true
		}
	}
	return false
}

func StreamServerDownlinkEventsHandler(svcCtx *svc.ServiceContext) app.HandlerFunc {
	return func(c context.Context, ctx *app.RequestContext) {
		serverID, err := strconv.ParseInt(string(ctx.QueryArgs().Peek("server_id")), 10, 64)
		if err != nil || serverID <= 0 {
			writeHTTPResult(ctx, nil, xerr.NewErrCode(xerr.InvalidParams))
			return
		}
		// A stream spans many edits. GET-scoped Ent results would replay the initial state forever.
		c = entcache.Skip(c)
		pubsub, messages := subscribeServerUpdateEvents(c, svcCtx.Redis, serverID)
		snapshot, err := buildServerDownlinkSnapshot(c, svcCtx, serverID)
		if err != nil {
			if pubsub != nil {
				_ = pubsub.Close()
			}
			writeServerReportResult(ctx, err)
			return
		}
		command, err := serverlogic.NewNodeUpdateLogic(c, svcCtx).GetCommand(serverID)
		if err != nil {
			if pubsub != nil {
				_ = pubsub.Close()
			}
			writeHTTPResult(ctx, nil, err)
			return
		}

		capable := supportsAlyra(ctx)
		if !capable && requiresAlyra(snapshot.Config) {
			if pubsub != nil {
				_ = pubsub.Close()
			}
			ctx.SetStatusCode(406)
			return
		}
		output := setServerSSEBody(ctx)
		go serveServerDownlinkStream(c, svcCtx, serverID, output, pubsub, messages, snapshot, command, capable)
	}
}

func buildServerDownlinkSnapshot(ctx context.Context, svcCtx *svc.ServiceContext, serverID int64) (*serverDownlinkSnapshot, error) {
	generation, err := node.ServerCacheGeneration(ctx, svcCtx.Redis, serverID)
	if err != nil {
		return nil, err
	}
	config, err := serverlogic.QueryServerDownlinkConfig(ctx, svcCtx, &types.QueryServerConfigRequest{ServerID: serverID})
	if err != nil {
		return nil, err
	}
	snapshot := &serverDownlinkSnapshot{
		Config: config,
		Users:  make(map[string][]types.ServerUser, len(config.Protocols)),
		Alive:  make(map[string]map[int64]int64, len(config.Protocols)),
	}
	devices := serverlogic.DeviceService{Service: svcCtx}
	for _, protocol := range config.Protocols {
		key := protocol.Type + ":" + protocol.Id
		request := &types.GetServerUserListRequest{ServerCommon: types.ServerCommon{
			ServerId: serverID, Protocol: protocol.Type, ProtocolId: protocol.Id,
		}}
		userLogic := serverlogic.NewGetServerUserListLogic(ctx, svcCtx, serverlogic.RequestMeta{})
		userList, err := userLogic.GetServerUserList(request)
		if err != nil {
			return nil, err
		}
		var revision string
		if protocol.AlyraIngress != nil {
			revision = protocol.AlyraIngress.Revision
		}
		if userList == nil || revision != userLogic.AlyraRevision() {
			return nil, node.ErrServerBusy
		}
		snapshot.Users[key] = userList.Users
		if protocol.AlyraIngress != nil {
			// The protected roster contains real subscriptions only. Use that
			// exact snapshot, not a separately cached (possibly older) index.
			ids := make([]int64, 0, len(userList.Users))
			for _, user := range userList.Users {
				ids = append(ids, user.Id)
			}
			snapshot.Alive[key], err = node.CountDeviceLeases(ctx, svcCtx.Redis, ids)
			if err != nil {
				return nil, err
			}
			continue
		}
		alive, err := devices.GetServerAliveList(ctx, request)
		if err != nil {
			return nil, err
		}
		snapshot.Alive[key] = alive.Alive
	}
	current, err := node.ServerCacheGeneration(ctx, svcCtx.Redis, serverID)
	if err != nil {
		return nil, err
	}
	if current != generation {
		return nil, node.ErrServerBusy
	}
	return snapshot, nil
}

func serveServerDownlinkStream(ctx context.Context, svcCtx *svc.ServiceContext, serverID int64, output *io.PipeWriter, pubsub *redis.PubSub, messages <-chan *redis.Message, snapshot *serverDownlinkSnapshot, command *node.ServerUpdateCommand, capable bool) {
	defer output.Close()
	defer func() {
		if pubsub != nil {
			_ = pubsub.Close()
		}
	}()
	if err := writeDownlinkEvent(output, serverDownlinkEvent{Type: "stream.ready"}); err != nil {
		return
	}
	if err := writeDownlinkEvent(output, serverDownlinkEvent{Type: "server.snapshot", Snapshot: snapshot}); err != nil {
		return
	}
	lastUpdateNonce := ""
	if command != nil {
		lastUpdateNonce = command.Nonce
		if err := writeDownlinkEvent(output, serverDownlinkEvent{Type: "server.update", Nonce: command.Nonce, Version: command.Version}); err != nil {
			return
		}
	}

	heartbeat := startServerHeartbeat(ctx, svcCtx, serverID)
	defer heartbeat.Stop()
	aliveRefresh := time.NewTicker(30 * time.Second)
	defer aliveRefresh.Stop()
	cacheCatchup := time.NewTicker(time.Minute)
	defer cacheCatchup.Stop()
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
			switch message.Payload {
			case "cache":
				if err := heartbeat.refresh(ctx, svcCtx, serverID, output); err != nil {
					return
				}
				current, err := buildServerDownlinkSnapshot(ctx, svcCtx, serverID)
				if err != nil {
					logging.Sugar(logging.ModuleServer).Debugw("refresh server downlink snapshot skipped", zap.Int64("server_id", serverID), logging.Err(err))
					continue
				}
				if !capable && requiresAlyra(current.Config) {
					return
				}
				snapshot = current
				if err := writeDownlinkEvent(output, serverDownlinkEvent{Type: "server.snapshot", Snapshot: snapshot}); err != nil {
					return
				}
			case "alive":
				if err := writeServerAliveSnapshot(ctx, svcCtx, serverID, output, snapshot.Config.Protocols); err != nil {
					return
				}
			default:
				if strings.HasPrefix(message.Payload, "alive:") {
					protocolType, protocolID, ok := strings.Cut(strings.TrimPrefix(message.Payload, "alive:"), ":")
					if ok {
						protocol := types.Protocol{Type: protocolType, Id: protocolID}
						if err := writeServerAliveSnapshot(ctx, svcCtx, serverID, output, []types.Protocol{protocol}); err != nil {
							return
						}
					}
				}
			case "update":
				var err error
				lastUpdateNonce, err = writeCurrentServerUpdate(ctx, svcCtx, output, serverID, lastUpdateNonce)
				if err != nil {
					return
				}
			}
		case <-aliveRefresh.C:
			if err := writeServerAliveSnapshot(ctx, svcCtx, serverID, output, snapshot.Config.Protocols); err != nil {
				return
			}
			var err error
			lastUpdateNonce, err = writeCurrentServerUpdate(ctx, svcCtx, output, serverID, lastUpdateNonce)
			if err != nil {
				return
			}
		case <-cacheCatchup.C:
			if err := heartbeat.refresh(ctx, svcCtx, serverID, output); err != nil {
				return
			}
			current, err := buildServerDownlinkSnapshot(ctx, svcCtx, serverID)
			if err != nil {
				logging.Sugar(logging.ModuleServer).Debugw("refresh server downlink snapshot skipped", zap.Int64("server_id", serverID), logging.Err(err))
				continue
			}
			if !capable && requiresAlyra(current.Config) {
				return
			}
			snapshot = current
			if err := writeDownlinkEvent(output, serverDownlinkEvent{Type: "server.snapshot", Snapshot: snapshot}); err != nil {
				return
			}
		case <-heartbeat.C:
			if err := writeServerHeartbeat(output); err != nil {
				return
			}
		case <-resubscribe.C:
			if messages == nil {
				pubsub, messages = subscribeServerUpdateEvents(ctx, svcCtx.Redis, serverID)
			}
		}
	}
}

func writeServerAliveSnapshot(ctx context.Context, svcCtx *svc.ServiceContext, serverID int64, output io.Writer, protocols []types.Protocol) error {
	devices := serverlogic.DeviceService{Service: svcCtx}
	for _, protocol := range protocols {
		request := &types.GetServerUserListRequest{ServerCommon: types.ServerCommon{
			ServerId: serverID, Protocol: protocol.Type, ProtocolId: protocol.Id,
		}}
		alive, err := devices.GetServerAliveList(ctx, request)
		if err != nil {
			return err
		}
		if err := writeDownlinkEvent(output, serverDownlinkEvent{
			Type: "server.alive", Protocol: protocol.Type, ProtocolID: protocol.Id, Alive: alive.Alive,
		}); err != nil {
			return err
		}
	}
	return nil
}

func writeCurrentServerUpdate(ctx context.Context, svcCtx *svc.ServiceContext, output io.Writer, serverID int64, lastNonce string) (string, error) {
	command, err := serverlogic.NewNodeUpdateLogic(ctx, svcCtx).GetCommand(serverID)
	if err != nil {
		logging.Sugar(logging.ModuleServer).Debugw("refresh server update command skipped", zap.Int64("server_id", serverID), logging.Err(err))
		return lastNonce, nil
	}
	if command == nil || command.Nonce == lastNonce {
		return lastNonce, nil
	}
	if err := writeDownlinkEvent(output, serverDownlinkEvent{Type: "server.update", Nonce: command.Nonce, Version: command.Version}); err != nil {
		return lastNonce, err
	}
	return command.Nonce, nil
}

func writeDownlinkEvent(output io.Writer, event serverDownlinkEvent) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "event: %s\ndata: %s\n\n", event.Type, data)
	return err
}
