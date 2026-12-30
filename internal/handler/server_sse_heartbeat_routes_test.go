package handler

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/network/standard"
	"github.com/perfect-panel/server/internal/middleware"
	"github.com/stretchr/testify/require"
)

func TestNodeSSEStreamsUseAndReloadHeartbeatSettings(t *testing.T) {
	f := newRouteFixture(t)
	_, admin := f.account(true)
	f.request(http.MethodPut, "/v1/admin/system/node_config", admin, `{"node_secret":"heartbeat-fixture","sse_heartbeat_interval":1,"outbound":[]}`, http.StatusOK)
	record := f.client.Server.Create().SetName("Heartbeat fixture").SetProtocols(`[]`).SaveX(t.Context())
	saveOverride := func(seconds string) {
		t.Helper()
		f.request(http.MethodPost, "/v1/admin/server/node_config/update", admin, fmt.Sprintf(`{"server_id":%d,"sse_heartbeat_interval":%s,"inherit_ip_strategy":true,"inherit_dns":true,"inherit_block":true,"inherit_outbound":true}`, record.ID, seconds), http.StatusOK)
	}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	engine := server.New(server.WithListener(listener), server.WithTransport(standard.NewTransporter), server.WithDisablePrintRoute(true))
	engine.Use(middleware.TraceMiddleware(f.service), middleware.EntCacheMiddleware(), middleware.LoggerMiddleware(f.service))
	RegisterNativeHandlers(engine, f.service)
	stopped := make(chan error, 1)
	go func() { stopped <- engine.Run() }()
	t.Cleanup(func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := engine.Shutdown(shutdown); err != nil {
			t.Error(err)
			_ = listener.Close()
		}
		select {
		case err := <-stopped:
			require.NoError(t, err)
		case <-shutdown.Done():
			t.Error("sse test server did not stop")
		}
	})

	for _, endpoint := range []string{"downlink/events", "update/events"} {
		t.Run(endpoint, func(t *testing.T) {
			saveOverride("null")
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			address := fmt.Sprintf("http://%s/v1/server/%s?server_id=%d&secret_key=heartbeat-fixture", listener.Addr(), endpoint, record.ID)
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
			require.NoError(t, err)
			request.Header.Set("Accept", "text/event-stream")
			response, err := http.DefaultClient.Do(request)
			require.NoError(t, err)
			defer response.Body.Close()
			require.Equal(t, http.StatusOK, response.StatusCode)
			require.Equal(t, "text/event-stream; charset=utf-8", response.Header.Get("Content-Type"))
			require.Contains(t, response.Header.Get("Cache-Control"), "no-store")
			reader := bufio.NewReader(response.Body)
			waitForLine := func(expected string) time.Time {
				t.Helper()
				for {
					line, err := reader.ReadString('\n')
					require.NoError(t, err, "waiting for %q", expected)
					if line == expected {
						return time.Now()
					}
				}
			}
			if endpoint == "downlink/events" {
				waitForLine("event: server.snapshot\n")
			} else {
				waitForLine(": keep-alive\n") // Initial comment, not a periodic tick.
			}
			waitForLine(": keep-alive\n")
			saveOverride("2")
			changed := waitForLine(": keep-alive\n")
			require.GreaterOrEqual(t, waitForLine(": keep-alive\n").Sub(changed), 1500*time.Millisecond, "the existing connection should use the new interval")
		})
	}
}
