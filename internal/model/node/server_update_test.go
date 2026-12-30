package node

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestServerUpdateDeadlineAllowsRetryButRejectsLateReceipt(t *testing.T) {
	ctx := t.Context()
	client := deletionClient(t)
	server := client.Server.Create().SaveX(ctx)
	model := NewModel(client, nil)
	deadline := time.Now().UTC().Truncate(time.Millisecond)
	dispatched := deadline.Add(-ServerUpdateTimeout)
	require.NoError(t, model.QueueServerUpdate(ctx, server.ID, "old", "latest", dispatched))
	require.ErrorIs(t, model.QueueServerUpdate(ctx, server.ID, "early-retry", "latest", deadline.Add(-time.Millisecond)), ErrServerUpdatePending)
	command, err := model.GetServerUpdateCommand(ctx, server.ID)
	require.NoError(t, err)
	require.Nil(t, command)

	accepted, err := model.CompleteServerUpdate(ctx, server.ID, "old", "SUCCESS", "v2", "", deadline)
	require.NoError(t, err)
	require.False(t, accepted)
	require.NoError(t, model.QueueServerUpdate(ctx, server.ID, "retry", "latest", deadline))
	command, err = model.GetServerUpdateCommand(ctx, server.ID)
	require.NoError(t, err)
	require.Equal(t, &ServerUpdateCommand{Nonce: "retry", Version: "latest"}, command)
	accepted, err = model.CompleteServerUpdate(ctx, server.ID, "retry", "SUCCESS", "v3", "", deadline.Add(time.Second))
	require.NoError(t, err)
	require.True(t, accepted)
}
