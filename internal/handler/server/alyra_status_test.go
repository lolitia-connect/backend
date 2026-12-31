package server

import (
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/perfect-panel/server/internal/logic/alyraack"
	"github.com/stretchr/testify/require"
)

func TestStatusAcknowledgesOnlyAppliedAlyraRevision(t *testing.T) {
	f := newNodeHTTPFixture(t)
	ctx := t.Context()
	cache := f.service.Redis
	request := func(body string, extra ...ut.Header) {
		extra = append(extra, ut.Header{Key: "Content-Type", Value: "application/json"})
		requireNodeResultCode(t, f.request(http.MethodPost, f.v1("status"), []byte(body), extra...), false, 200)
	}
	request(`{"alyra_services":{"l4s-a":"31"},"alyra_revision":"r2"}`, ut.Header{Key: "X-Node-Alyra-Ingress", Value: "1"})
	require.True(t, alyraack.Usable(ctx, cache, f.serverID, "vless", "edge"))
	require.False(t, alyraack.Usable(ctx, cache, f.serverID, "vless", "alt"))
	require.False(t, alyraack.Applied(ctx, cache, f.serverID, "vless", "edge", "l4s-a", "31", "r1"))
	require.False(t, alyraack.Applied(ctx, cache, f.serverID, "vless", "edge", "l4s-a", "32", "r2"))
	require.True(t, alyraack.Applied(ctx, cache, f.serverID, "vless", "edge", "l4s-a", "31", "r2"))
	require.True(t, alyraack.Applied(ctx, cache, f.serverID, "vless", "edge", "l4s-disabled", "", "r2"))
	request(`{"cpu":0}`)
	require.False(t, alyraack.Usable(ctx, cache, f.serverID, "vless", "edge"))
}
