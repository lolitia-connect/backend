package orderLogic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/logic/public/order"
	"github.com/perfect-panel/server/internal/svc"
	internal "github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/perfect-panel/server/queue/types"
	"go.uber.org/zap"
)

// pendingRecheckDelay is how long a deferred close waits before asking the
// gateway again. It replaces retry-exhaustion polling: an order that is still
// payable is a normal state, not a failure.
const pendingRecheckDelay = 30 * time.Minute

// maxPendingRechecks bounds how long a pending order is re-checked before the
// task stops. 24 re-checks keep the ~12h window the retry budget used to cover,
// without consuming the queue's failure accounting.
const maxPendingRechecks = 24

type DeferCloseOrderLogic struct {
	svc *svc.ServiceContext
}

func NewDeferCloseOrderLogic(svc *svc.ServiceContext) *DeferCloseOrderLogic {
	return &DeferCloseOrderLogic{
		svc: svc,
	}
}

func (l *DeferCloseOrderLogic) ProcessTask(ctx context.Context, task *asynq.Task) error {
	logger := logging.NamedLogger(logging.ModuleOrder)
	payload := types.DeferCloseOrderPayload{}
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		// A payload this worker cannot decode will never decode on a retry.
		logger.Warn("close order payload invalid", logging.Err(err))
		return fmt.Errorf("invalid close-order payload: %w", asynq.SkipRetry)
	}
	if payload.OrderNo == "" {
		logger.Warn("close order payload missing order number")
		return fmt.Errorf("close-order number is empty: %w", asynq.SkipRetry)
	}
	err := order.NewCloseOrderLogic(ctx, l.svc).ExpireOrder(&internal.CloseOrderRequest{
		OrderNo: payload.OrderNo,
	})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, order.ErrClosePending):
		l.schedulePendingRecheck(ctx, payload)
		return nil
	case isTerminalOrderError(err):
		// The order no longer exists or already left the pending state, so the
		// task has nothing left to do.
		logger.Debug("close order skipped",
			zap.String("order_no", payload.OrderNo),
			logging.Err(err),
		)
		return nil
	default:
		return err
	}
}

// schedulePendingRecheck re-enqueues the check instead of returning an error:
// the queue would otherwise record a normal waiting state as a failed attempt
// and later archive the task as "retry exhausted".
func (l *DeferCloseOrderLogic) schedulePendingRecheck(ctx context.Context, payload types.DeferCloseOrderPayload) {
	logger := logging.NamedLogger(logging.ModuleOrder)
	fields := []zap.Field{zap.String("order_no", payload.OrderNo), zap.Int("recheck", payload.Recheck)}
	if payload.Recheck >= maxPendingRechecks {
		// The gateway kept withholding confirmation for the whole window. The
		// order stays open until it can be closed safely, so this is a trend to
		// watch rather than a failure that needs someone to step in.
		logger.Warn("close order still waiting for gateway after deadline", fields...)
		return
	}
	if l.svc.Queue == nil {
		return
	}
	payload.Recheck++
	encoded, err := json.Marshal(payload)
	if err != nil {
		logger.Warn("close order recheck payload marshal failed", logging.Err(err))
		return
	}
	task := asynq.NewTask(types.DeferCloseOrder, encoded,
		asynq.ProcessIn(pendingRecheckDelay),
		asynq.Unique(pendingRecheckDelay),
		asynq.MaxRetry(3),
	)
	if _, err := l.svc.Queue.EnqueueContext(ctx, task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		logger.Warn("close order recheck enqueue failed", append(fields, logging.Err(err))...)
		return
	}
	logger.Debug("close order recheck scheduled", fields...)
}

// isTerminalOrderError reports whether the close attempt hit a state no amount
// of retrying can change.
func isTerminalOrderError(err error) bool {
	code, ok := xerr.CodeOf(err)
	if !ok {
		return false
	}
	switch code {
	case xerr.OrderNotExist, xerr.OrderStatusError:
		return true
	default:
		return false
	}
}
