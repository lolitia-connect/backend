package nodeconfig

import (
	"context"
	"strconv"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/system"
	"github.com/perfect-panel/server/internal/repository"
)

const (
	SSEHeartbeatIntervalKey           = "SSEHeartbeatInterval"
	DefaultSSEHeartbeatInterval int64 = 10
)

func validSSEHeartbeatOverride(value *int64) bool {
	return value != nil && validSSEHeartbeatInterval(*value)
}

func validSSEHeartbeatInterval(seconds int64) bool {
	return seconds >= 1 && seconds <= 30
}

func SSEHeartbeatIntervalOrDefault(seconds int64) int64 {
	if validSSEHeartbeatInterval(seconds) {
		return seconds
	}
	return DefaultSSEHeartbeatInterval
}

func GlobalSSEHeartbeatInterval(ctx context.Context, store system.Model) (int64, error) {
	setting, err := store.FindByCategoryKey(ctx, "server", SSEHeartbeatIntervalKey)
	if ent.IsNotFound(err) {
		return DefaultSSEHeartbeatInterval, nil
	}
	if err != nil {
		return 0, err
	}
	seconds, _ := strconv.ParseInt(setting.Value, 10, 64)
	return SSEHeartbeatIntervalOrDefault(seconds), nil
}

func ResolveSSEHeartbeatInterval(ctx context.Context, store repository.Store, serverID int64) (int64, error) {
	override, err := store.Node().FindServerConfigOverride(ctx, serverID)
	if err != nil {
		return 0, err
	}
	if override != nil && validSSEHeartbeatOverride(override.SSEHeartbeatInterval) {
		return *override.SSEHeartbeatInterval, nil
	}
	return GlobalSSEHeartbeatInterval(ctx, store.System())
}
