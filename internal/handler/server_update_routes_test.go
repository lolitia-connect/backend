package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/stretchr/testify/require"
)

func TestServerUpdateDispatchAndNodeReportOverHTTP(t *testing.T) {
	f := newRouteFixture(t)
	ctx := t.Context()
	_, admin := f.account(true)
	_, member := f.account(false)
	server := f.client.Server.Create().SetName("Update target").SetProtocols("[]").SaveX(ctx)
	f.service.Config.Node.NodeSecret = "node-http-secret"
	RegisterNativeHandlers(f.router.Hertz(), f.service)
	const adminPath = "/v1/admin/server/upgrade"

	f.request(http.MethodPost, adminPath, member, fmt.Sprintf(`{"id":"%d"}`, server.ID), xerr.InvalidAccess)
	f.request(http.MethodPost, adminPath, admin, fmt.Sprintf(`{"id":"%d"}`, server.ID), http.StatusOK)
	queued := f.client.Server.GetX(ctx, server.ID)
	require.NotEmpty(t, queued.UpdateNonce)
	require.Equal(t, "latest", queued.UpdateVersion)
	require.Equal(t, "PENDING", queued.LastUpdateStatus)
	f.request(http.MethodPost, adminPath, admin, fmt.Sprintf(`{"id":"%d"}`, server.ID), 409)
	f.request(http.MethodPost, "/v1/admin/server/delete", admin, fmt.Sprintf(`{"id":"%d"}`, server.ID), 409)

	commandReply := f.request(http.MethodGet,
		fmt.Sprintf("/v1/server/update/command?server_id=%d&secret_key=node-http-secret", server.ID), "", "", http.StatusOK)
	var command struct {
		Nonce   string `json:"nonce"`
		Version string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(commandReply, &command))
	require.Equal(t, queued.UpdateNonce, command.Nonce)
	require.Equal(t, "latest", command.Version)

	base := fmt.Sprintf("/v1/server/update/report?server_id=%d&secret_key=node-http-secret", server.ID)
	f.request(http.MethodPost, base, "", `{"nonce":"stale","status":"SUCCESS","version":"v2"}`, 409)
	f.request(http.MethodPost, base, "", fmt.Sprintf(`{"nonce":%q,"status":"SUCCESS","version":"v2"}`, command.Nonce), http.StatusOK)
	finished := f.client.Server.GetX(ctx, server.ID)
	require.Empty(t, finished.UpdateNonce)
	require.Empty(t, finished.UpdateVersion)
	require.Equal(t, "SUCCESS", finished.LastUpdateStatus)
	require.Equal(t, "v2", finished.LastUpdateVersion)

	commandReply = f.request(http.MethodGet,
		fmt.Sprintf("/v1/server/update/command?server_id=%d&secret_key=node-http-secret", server.ID), "", "", http.StatusOK)
	require.Equal(t, "null", string(commandReply))

	var list types.FilterServerListResponse
	data := f.request(http.MethodGet, "/v1/admin/server/list?page=1&size=10", admin, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &list))
	require.Len(t, list.List, 1)
	require.False(t, list.List[0].UpdatePending)
	require.Equal(t, "SUCCESS", list.List[0].LastUpdateStatus)
	require.Equal(t, "v2", list.List[0].LastUpdateVersion)
}
