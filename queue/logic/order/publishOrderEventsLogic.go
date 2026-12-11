package orderLogic

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/hibiken/asynq"
	"go.uber.org/zap"

	"github.com/perfect-panel/server/internal/model/order"
	"github.com/perfect-panel/server/internal/orderstream"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/queue/types"
)

// PublishOrderEventsLogic drains the durable order event outbox into Redis.
//
// Publishing is deliberately separate from writing an event: a Redis outage can
// delay a notification but can never roll back a committed payment state. An
// event that fails to publish stays unpublished and is retried, and the stream
// handler can also read it straight from the outbox.
type PublishOrderEventsLogic struct {
	svcCtx *svc.ServiceContext
}

func NewPublishOrderEventsLogic(svcCtx *svc.ServiceContext) *PublishOrderEventsLogic {
	return &PublishOrderEventsLogic{svcCtx: svcCtx}
}

func (l *PublishOrderEventsLogic) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	logger := logging.NamedLogger(logging.ModuleOrder)
	events, err := l.svcCtx.Store.OrderEvent().ListUnpublished(ctx, 500)
	if err != nil {
		return err
	}
	published := 0
	for _, event := range events {
		if event.EventType == order.EventOrderFulfilled && order.ParseEventPayload(event.Payload).RecalculateGroup {
			id := fmt.Sprintf("group:order-event:%d", event.Id)
			_, err := l.svcCtx.Queue.EnqueueContext(ctx, asynq.NewTask(types.OrderRecalculateGroup, nil), asynq.TaskID(id), asynq.Retention(24*time.Hour), asynq.MaxRetry(3))
			if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
				return err
			}
		}
		// The message is only a wake-up hint carrying the event id; subscribers
		// read the durable row themselves.
		if err := l.svcCtx.Redis.Publish(ctx, orderstream.Channel(event.OrderNo), strconv.FormatInt(event.Id, 10)).Err(); err != nil {
			// Stop at the first failure so the backlog is retried in order
			// instead of fanning out past the event that could not be sent.
			if logging.ShuttingDown() {
				logger.Debug("order event publish stopped by shutdown",
					zap.Int("published_count", published),
					logging.Err(err),
				)
				return nil
			}
			// A Redis outage is an infrastructure failure: the task is retried
			// and the error handler records the final outcome.
			logger.Debug("order event publish failed",
				zap.Int("published_count", published),
				logging.Err(err),
			)
			return err
		}
		if _, err := l.svcCtx.Store.OrderEvent().MarkPublished(ctx, event.Id, time.Now()); err != nil {
			return err
		}
		published++
	}
	if published > 0 {
		logger.Debug("order events published", zap.Int("published", published))
	}
	return nil
}
