package handler

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	hertzserver "github.com/cloudwego/hertz/pkg/app/server"
	"github.com/perfect-panel/server/ent"
	nodeHandler "github.com/perfect-panel/server/internal/handler/server"
	"github.com/perfect-panel/server/internal/middleware"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/stretchr/testify/require"
)

func TestServerUpdateDispatchAndNodeReportOverHTTP(t *testing.T) {
	f := newRouteFixture(t)
	ctx := t.Context()
	_, admin := f.account(true)
	_, member := f.account(false)
	server := f.client.Server.Create().SetName("Update target").SetProtocols(`[{"id":"edge","type":"vless","enable":true,"port":443,"transport":"tcp"}]`).SaveX(ctx)
	f.service.Config.Node.NodeSecret = "node-http-secret"
	const adminPath = "/v1/admin/server/upgrade"
	require.NoError(t, f.service.Store.Node().QueueServerUpdate(ctx, server.ID, "expired-command", "latest", time.Now().UTC().Add(-node.ServerUpdateTimeout)))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	serverHTTP := hertzserver.New(hertzserver.WithHostPorts(address))
	serverHTTP.Use(middleware.TraceMiddleware(f.service), middleware.EntCacheMiddleware(), middleware.LoggerMiddleware(f.service))
	serverGroup := serverHTTP.Group("/v1/server", nodeHandler.ServerMiddleware(f.service))
	serverGroup.GET("/update/command", nodeHandler.GetServerUpdateCommandHandler(f.service))
	serverGroup.GET("/update/events", nodeHandler.StreamServerUpdateEventsHandler(f.service))
	serverGroup.GET("/downlink/events", nodeHandler.StreamServerDownlinkEventsHandler(f.service))
	serverGroup.POST("/update/report", nodeHandler.ReportServerUpdateStatusHandler(f.service))
	go func() { _ = serverHTTP.Run() }()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = serverHTTP.Shutdown(shutdownCtx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		connection, dialErr := net.DialTimeout("tcp", listener.Addr().String(), 100*time.Millisecond)
		if dialErr == nil {
			_ = connection.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Hertz test server did not start: %v", dialErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	streamCtx, cancelStream := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStream()
	streamRequest, err := http.NewRequestWithContext(streamCtx, http.MethodGet,
		fmt.Sprintf("http://%s/v1/server/update/events?server_id=%d&secret_key=node-http-secret", listener.Addr(), server.ID), nil)
	require.NoError(t, err)
	streamResponse, err := http.DefaultClient.Do(streamRequest)
	require.NoError(t, err)
	defer streamResponse.Body.Close()
	require.Equal(t, http.StatusOK, streamResponse.StatusCode)
	require.Equal(t, "text/event-stream; charset=utf-8", streamResponse.Header.Get("Content-Type"))
	streamReader := bufio.NewReader(streamResponse.Body)
	readSSECommand := func(reader *bufio.Reader) json.RawMessage {
		t.Helper()
		var payload json.RawMessage
		for {
			line, readErr := reader.ReadString('\n')
			require.NoError(t, readErr)
			if strings.HasPrefix(line, "data:") {
				payload = json.RawMessage(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
			if line == "\n" && payload != nil {
				return payload
			}
		}
	}
	heartbeatLine, err := streamReader.ReadString('\n')
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(heartbeatLine, ":"))
	blankLine, err := streamReader.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "\n", blankLine)

	f.request(http.MethodPost, adminPath, member, fmt.Sprintf(`{"id":"%d"}`, server.ID), xerr.InvalidAccess)
	f.request(http.MethodPost, adminPath, admin, fmt.Sprintf(`{"id":"%d"}`, server.ID), http.StatusOK)
	queued := f.client.Server.GetX(ctx, server.ID)
	require.NotEmpty(t, queued.UpdateNonce)
	require.Equal(t, "latest", queued.UpdateVersion)
	require.Equal(t, "PENDING", queued.LastUpdateStatus)
	fallbackRequest, err := http.NewRequestWithContext(streamCtx, http.MethodGet,
		fmt.Sprintf("http://%s/v1/server/update/command?server_id=%d&secret_key=node-http-secret", listener.Addr(), server.ID), nil)
	require.NoError(t, err)
	fallbackResponse, err := http.DefaultClient.Do(fallbackRequest)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, fallbackResponse.StatusCode)
	defer fallbackResponse.Body.Close()
	var fallbackEnvelope struct {
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, json.NewDecoder(fallbackResponse.Body).Decode(&fallbackEnvelope))
	fallbackBody := fallbackEnvelope.Data
	var fallbackCommand struct {
		Nonce   string `json:"nonce"`
		Version string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(fallbackBody, &fallbackCommand))
	require.Equal(t, queued.UpdateNonce, fallbackCommand.Nonce)
	require.Equal(t, queued.UpdateVersion, fallbackCommand.Version)
	downlinkRequest, err := http.NewRequestWithContext(streamCtx, http.MethodGet,
		fmt.Sprintf("http://%s/v1/server/downlink/events?server_id=%d&secret_key=node-http-secret", listener.Addr(), server.ID), nil)
	require.NoError(t, err)
	downlinkResponse, err := http.DefaultClient.Do(downlinkRequest)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, downlinkResponse.StatusCode)
	downlinkReader := bufio.NewReader(downlinkResponse.Body)
	_, err = downlinkReader.ReadString('\n')
	require.NoError(t, err)
	_, err = downlinkReader.ReadString('\n')
	require.NoError(t, err)
	var initialSnapshot map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(readSSECommand(downlinkReader), &initialSnapshot))
	var snapshotType string
	require.NoError(t, json.Unmarshal(initialSnapshot["type"], &snapshotType))
	require.Equal(t, "server.snapshot", snapshotType)
	var serverSnapshot map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(initialSnapshot["snapshot"], &serverSnapshot))
	require.NotEmpty(t, serverSnapshot["config"])
	var pushedUsers map[string][]json.RawMessage
	require.NoError(t, json.Unmarshal(serverSnapshot["users"], &pushedUsers))
	require.Contains(t, pushedUsers, "vless:edge")
	var pushedAlive map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(serverSnapshot["alive"], &pushedAlive))
	require.Contains(t, pushedAlive, "vless:edge")
	var pushedUpdate map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(readSSECommand(downlinkReader), &pushedUpdate))
	var pushedType, pushedNonce string
	require.NoError(t, json.Unmarshal(pushedUpdate["type"], &pushedType))
	require.NoError(t, json.Unmarshal(pushedUpdate["nonce"], &pushedNonce))
	require.Equal(t, "server.update", pushedType)
	require.Equal(t, queued.UpdateNonce, pushedNonce)
	require.NoError(t, f.service.Redis.Publish(ctx, node.ServerUpdateChannel(server.ID), node.ServerAliveDownlinkEvent("vless", "edge")).Err())
	var aliveEvent map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(readSSECommand(downlinkReader), &aliveEvent))
	var aliveType, aliveProtocol, aliveProtocolID string
	require.NoError(t, json.Unmarshal(aliveEvent["type"], &aliveType))
	require.NoError(t, json.Unmarshal(aliveEvent["protocol"], &aliveProtocol))
	require.NoError(t, json.Unmarshal(aliveEvent["protocol_id"], &aliveProtocolID))
	require.Equal(t, "server.alive", aliveType)
	require.Equal(t, "vless", aliveProtocol)
	require.Equal(t, "edge", aliveProtocolID)
	f.client.Server.UpdateOneID(server.ID).SetProtocols(`[{"id":"edge","type":"vless","enable":false,"port":443,"transport":"tcp"}]`).ExecX(ctx)
	require.NoError(t, f.service.Store.Node().ClearServerCache(ctx, server.ID))
	var changed struct {
		Type     string `json:"type"`
		Snapshot struct {
			Config types.QueryServerConfigResponse `json:"config"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(readSSECommand(downlinkReader), &changed))
	require.Equal(t, "server.snapshot", changed.Type)
	require.Equal(t, []types.Protocol{}, changed.Snapshot.Config.Protocols)
	require.NoError(t, downlinkResponse.Body.Close())
	f.request(http.MethodPost, adminPath, admin, fmt.Sprintf(`{"id":"%d"}`, server.ID), 409)

	var command struct {
		Nonce   string `json:"nonce"`
		Version string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(readSSECommand(streamReader), &command))
	require.Equal(t, queued.UpdateNonce, command.Nonce)
	require.Equal(t, "latest", command.Version)

	reconnectRequest, err := http.NewRequestWithContext(streamCtx, http.MethodGet,
		fmt.Sprintf("http://%s/v1/server/update/events?server_id=%d&secret_key=node-http-secret", listener.Addr(), server.ID), nil)
	require.NoError(t, err)
	reconnectResponse, err := http.DefaultClient.Do(reconnectRequest)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, reconnectResponse.StatusCode)
	reconnectReader := bufio.NewReader(reconnectResponse.Body)
	_, err = reconnectReader.ReadString('\n')
	require.NoError(t, err)
	_, err = reconnectReader.ReadString('\n')
	require.NoError(t, err)
	var replayedCommand struct {
		Nonce   string `json:"nonce"`
		Version string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(readSSECommand(reconnectReader), &replayedCommand))
	require.Equal(t, queued.UpdateNonce, replayedCommand.Nonce)
	require.NoError(t, reconnectResponse.Body.Close())

	base := fmt.Sprintf("http://%s/v1/server/update/report?server_id=%d&secret_key=node-http-secret", listener.Addr(), server.ID)
	report := func(body string, want uint32) {
		t.Helper()
		response, err := http.Post(base, "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer response.Body.Close()
		require.Equal(t, http.StatusOK, response.StatusCode)
		var reply struct {
			Code uint32 `json:"code"`
		}
		require.NoError(t, json.NewDecoder(response.Body).Decode(&reply))
		require.Equal(t, want, reply.Code)
	}
	report(`{"nonce":"stale","status":"SUCCESS","version":"v2"}`, 409)
	report(fmt.Sprintf(`{"nonce":%q,"status":"SUCCESS","version":"v2"}`, command.Nonce), http.StatusOK)
	finished := f.client.Server.GetX(ctx, server.ID)
	require.Empty(t, finished.UpdateNonce)
	require.Empty(t, finished.UpdateVersion)
	require.Equal(t, "SUCCESS", finished.LastUpdateStatus)
	require.Equal(t, "v2", finished.LastUpdateVersion)

	var list types.FilterServerListResponse
	data := f.request(http.MethodGet, "/v1/admin/server/list?page=1&size=10", admin, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &list))
	require.Len(t, list.List, 1)
	require.False(t, list.List[0].UpdatePending)
	require.Equal(t, "SUCCESS", list.List[0].LastUpdateStatus)
	require.Equal(t, "v2", list.List[0].LastUpdateVersion)
}

func TestExpiredServerUpdateIsNotDeliveredAndDoesNotBlockRetry(t *testing.T) {
	f := newRouteFixture(t)
	ctx := t.Context()
	_, admin := f.account(true)
	server := f.client.Server.Create().SetName("Timeout target").SaveX(ctx)
	f.service.Config.Node.NodeSecret = "update-timeout-fixture"
	group := f.router.Hertz().Group("/v1/server", nodeHandler.ServerMiddleware(f.service))
	group.GET("/update/command", nodeHandler.GetServerUpdateCommandHandler(f.service))
	group.POST("/update/report", nodeHandler.ReportServerUpdateStatusHandler(f.service))
	query := fmt.Sprintf("?server_id=%d&secret_key=update-timeout-fixture", server.ID)
	id := fmt.Sprintf(`{"id":"%d"}`, server.ID)
	old := time.Now().UTC().Add(-node.ServerUpdateTimeout - time.Second).Truncate(time.Millisecond)
	require.NoError(t, f.service.Store.Node().QueueServerUpdate(ctx, server.ID, "expired-command", "latest", old))

	var command *node.ServerUpdateCommand
	raw := f.request(http.MethodGet, "/v1/server/update/command"+query, "", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(raw, &command))
	require.Nil(t, command)
	const lateReport = `{"nonce":"expired-command","status":"SUCCESS","version":"v2"}`
	f.request(http.MethodPost, "/v1/server/update/report"+query, "", lateReport, http.StatusConflict)

	var list types.FilterServerListResponse
	require.NoError(t, json.Unmarshal(f.request(http.MethodGet, "/v1/admin/server/list?page=1&size=10", admin, "", http.StatusOK), &list))
	require.Len(t, list.List, 1)
	var detail types.Server
	path := fmt.Sprintf("/v1/admin/server/detail?id=%d", server.ID)
	require.NoError(t, json.Unmarshal(f.request(http.MethodGet, path, admin, "", http.StatusOK), &detail))
	for _, view := range []types.Server{list.List[0], detail} {
		require.False(t, view.UpdatePending)
		require.Equal(t, "TIMEOUT", view.LastUpdateStatus)
		require.Equal(t, old.UnixMilli(), view.LastUpdateAt)
	}

	f.request(http.MethodPost, "/v1/admin/server/upgrade", admin, id, http.StatusOK)
	queued := f.client.Server.GetX(ctx, server.ID)
	require.NotEmpty(t, queued.UpdateNonce)
	require.NotEqual(t, "expired-command", queued.UpdateNonce)
	f.request(http.MethodPost, "/v1/server/update/report"+query, "", lateReport, http.StatusConflict)
	require.Equal(t, queued.UpdateNonce, f.client.Server.GetX(ctx, server.ID).UpdateNonce)

	f.request(http.MethodPost, "/v1/admin/server/delete", admin, id, http.StatusOK)
	_, err := f.client.Server.Get(ctx, server.ID)
	require.True(t, ent.IsNotFound(err))
	f.request(http.MethodPost, "/v1/server/update/report"+query, "", fmt.Sprintf(`{"nonce":%q,"status":"SUCCESS","version":"v2"}`, queued.UpdateNonce), http.StatusConflict)
}
