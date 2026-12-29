package node

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	entserver "github.com/perfect-panel/server/ent/server"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

var (
	ErrServerUpdatePending = errors.New("server update already pending")
	ErrServerUpdateChanged = errors.New("server update command changed")
)

func ServerUpdateChannel(id int64) string {
	return fmt.Sprintf("server:update:%d", id)
}

func ServerAliveDownlinkEvent(protocol, protocolID string) string {
	return "alive:" + protocol + ":" + protocolID
}

func PublishServerDownlink(ctx context.Context, client *redis.Client, id int64, event string) {
	if client == nil || id <= 0 || event == "" {
		return
	}
	if err := client.Publish(ctx, ServerUpdateChannel(id), event).Err(); err != nil {
		eventType := event
		if strings.HasPrefix(eventType, "alive:") {
			eventType = "alive"
		}
		logging.Sugar(logging.ModuleServer).Debugw("publish node downlink event failed", zap.Int64("server_id", id), zap.String("event_type", eventType), logging.Err(err))
	}
}

type ServerUpdateCommand struct {
	Nonce   string `json:"nonce"`
	Version string `json:"version"`
}

func (m *customServerModel) QueueServerUpdate(ctx context.Context, id int64, nonce, version string, at time.Time) error {
	updated, err := m.db.Server.Update().
		Where(entserver.ID(id), entserver.UpdateNonceEQ("")).
		SetUpdateNonce(nonce).
		SetUpdateVersion(version).
		SetLastUpdateAt(at).
		SetLastUpdateStatus("PENDING").
		SetLastUpdateVersion("").
		SetLastUpdateError("").
		Save(ctx)
	if err != nil {
		return err
	}
	if updated != 0 {
		return nil
	}
	current, err := m.FindOneServer(ctx, id)
	if err != nil {
		return err
	}
	if current.UpdateNonce != "" {
		return ErrServerUpdatePending
	}
	return ErrServerUpdateChanged
}

func (m *customServerModel) GetServerUpdateCommand(ctx context.Context, id int64) (*ServerUpdateCommand, error) {
	server, err := m.FindOneServer(ctx, id)
	if err != nil {
		return nil, err
	}
	if server.UpdateNonce == "" {
		return nil, nil
	}
	return &ServerUpdateCommand{Nonce: server.UpdateNonce, Version: server.UpdateVersion}, nil
}

func (m *customServerModel) CompleteServerUpdate(ctx context.Context, id int64, nonce, status, version, message string, at time.Time) (bool, error) {
	updated, err := m.db.Server.Update().
		Where(entserver.ID(id), entserver.UpdateNonceEQ(nonce)).
		SetUpdateNonce("").
		SetUpdateVersion("").
		SetLastUpdateAt(at).
		SetLastUpdateStatus(status).
		SetLastUpdateVersion(strings.TrimSpace(version)).
		SetLastUpdateError(truncateUpdateMessage(message, 2048)).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return updated != 0, nil
}

func truncateUpdateMessage(message string, max int) string {
	message = strings.TrimSpace(message)
	runes := []rune(message)
	if len(runes) > max {
		return string(runes[:max])
	}
	return message
}
