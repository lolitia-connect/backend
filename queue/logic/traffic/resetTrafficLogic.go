package traffic

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/perfect-panel/server/internal/model/log"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/tasklock"
	"github.com/perfect-panel/server/queue/types"
	"go.uber.org/zap"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// ResetTrafficLogic handles traffic reset logic for different subscription cycles
// Supports three reset modes:
// - reset_cycle = 1: Reset on 1st of every month
// - reset_cycle = 2: Reset monthly based on subscription start date
// - reset_cycle = 3: Reset yearly based on subscription start date
type ResetTrafficLogic struct {
	svc *svc.ServiceContext
}

// Cache and retry configuration constants
const (
	maxRetryAttempts = 3
	retryDelay       = 30 * time.Minute
	lockTimeout      = 5 * time.Minute
)

// Cache keys
var (
	cacheKey      = "reset_traffic_cache"
	retryCountKey = "reset_traffic_retry_count"
	lockKey       = "reset_traffic_lock"
)

// resetTrafficCache stores the last reset time to prevent duplicate processing
type resetTrafficCache struct {
	LastResetTime time.Time
}

func NewResetTrafficLogic(svc *svc.ServiceContext) *ResetTrafficLogic {
	return &ResetTrafficLogic{
		svc: svc,
	}
}

// ProcessTask executes the traffic reset task for all subscription types with enhanced retry mechanism
//
// The task owns its retry budget (retryCountKey + delayed re-enqueue): a failure
// is either retried here in 30 minutes or reported and dropped. It therefore
// never returns a handler error, which would make the queue retry the same work
// on its own schedule and archive it as "retry exhausted" later.
func (l *ResetTrafficLogic) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	logger := logging.Sugar(logging.ModuleTraffic)
	startTime := time.Now()

	// Get current retry count
	retryCount := l.getRetryCount(ctx)
	logger.Debugw("traffic reset started", zap.Int("retry_count", retryCount))

	// Acquire distributed lock to prevent duplicate execution
	lock, held, lockErr := tasklock.Acquire(ctx, l.svc.Redis, lockKey, lockTimeout)
	if lockErr != nil {
		return lockErr
	}
	if !held {
		logger.Debug("traffic reset skipped, another run holds the lock")
		return nil
	}
	defer lock.Release(ctx)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := lock.KeepAlive(ctx, lockTimeout, cancel)
	defer stop()

	affected, err := l.runReset(ctx, startTime)
	if err != nil {
		l.handleFailure(ctx, logger, retryCount, err)
		return nil
	}
	l.clearRetryCount(ctx)
	logger.Infow("reset traffic task completed",
		zap.Int("subscription_count", affected),
		zap.Int("retry_count", retryCount),
		logging.DurationMS(time.Since(startTime)),
	)
	return nil
}

func (l *ResetTrafficLogic) runReset(ctx context.Context, startTime time.Time) (int, error) {
	logger := logging.Sugar(logging.ModuleTraffic)
	// Load last reset time from cache
	var cache resetTrafficCache
	cacheData, err := l.svc.Redis.Get(ctx, cacheKey).Result()
	switch {
	case errors.Is(err, redis.Nil):
		cache = resetTrafficCache{}
	case err != nil:
		logger.Debugw("traffic reset cache read failed, using defaults", logging.Err(err))
		cache = resetTrafficCache{}
	default:
		if decodeErr := json.Unmarshal([]byte(cacheData), &cache); decodeErr != nil {
			logger.Debugw("traffic reset cache decode failed, using defaults", logging.Err(decodeErr))
			cache = resetTrafficCache{}
		} else {
			logger.Debugw("traffic reset cache loaded", zap.Time("last_reset_at", cache.LastResetTime))
		}
	}

	// Execute reset operations in order: yearly -> monthly (1st) -> monthly (cycle)
	affected := 0
	for _, cycle := range []int{3, 1, 2} {
		reset, err := l.resetCycleCount(ctx, cycle, startTime)
		if err != nil {
			return affected, err
		}
		affected += reset
	}

	// Update cache with current time after successful processing
	encoded, marshalErr := json.Marshal(resetTrafficCache{LastResetTime: startTime})
	if marshalErr != nil {
		logger.Warnw("traffic reset cache marshal failed", logging.Err(marshalErr))
		return affected, nil
	}
	if cacheErr := l.svc.Redis.Set(ctx, cacheKey, encoded, 0).Err(); cacheErr != nil {
		// The reset itself succeeded; only the checkpoint is missing.
		logger.Warnw("traffic reset cache update failed", logging.Err(cacheErr))
		return affected, nil
	}
	logger.Debugw("traffic reset cache updated", zap.Time("last_reset_at", startTime))
	return affected, nil
}

// handleFailure applies the internal retry policy and records the outcome once.
func (l *ResetTrafficLogic) handleFailure(ctx context.Context, logger *zap.SugaredLogger, retryCount int, cause error) {
	retryable := l.isRetryableError(cause)
	if retryable && retryCount < maxRetryAttempts {
		l.setRetryCount(ctx, retryCount+1)
		// The handler owns its retry budget, so the queue must not retry too.
		task := asynq.NewTask(types.SchedulerResetTraffic, nil, asynq.MaxRetry(0))
		if _, retryErr := l.svc.Queue.Enqueue(task, asynq.ProcessIn(retryDelay)); retryErr != nil {
			logger.Debugw("traffic reset retry enqueue failed",
				zap.Int("retry_count", retryCount+1),
				logging.Err(cause),
				logging.Err(retryErr),
			)
			return
		}
		logger.Warnw("traffic reset retry scheduled",
			zap.Int("retry_count", retryCount+1),
			zap.Int("max_retry", maxRetryAttempts),
			zap.Duration("retry_in", retryDelay),
			logging.Err(cause),
		)
		return
	}
	// The internal retry budget is exhausted, or a retry cannot succeed.
	l.clearRetryCount(ctx)
	logger.Debugw("reset traffic task failed",
		zap.Int("retry_count", retryCount),
		zap.Int("max_retry", maxRetryAttempts),
		zap.Bool("retryable", retryable),
		logging.Err(cause),
	)
}

func firstDayResetAlreadyProcessed(now time.Time, cache resetTrafficCache) bool {
	return !cache.LastResetTime.IsZero() &&
		cache.LastResetTime.Year() == now.Year() &&
		cache.LastResetTime.Month() == now.Month()
}

// getRetryCount retrieves the current retry count from Redis
func (l *ResetTrafficLogic) resetCycle(ctx context.Context, cycle int, now time.Time) error {
	_, err := l.resetCycleCount(ctx, cycle, now)
	return err
}

// resetCycleCount resets one cycle and reports how many subscriptions changed.
func (l *ResetTrafficLogic) resetCycleCount(ctx context.Context, cycle int, now time.Time) (int, error) {
	plans, err := l.svc.Store.Subscribe().QueryResetCycleSubscribeIds(ctx, cycle)
	if err != nil {
		return 0, err
	}
	if len(plans) == 0 {
		return 0, nil
	}
	var ids []int64
	switch cycle {
	case 1:
		ids, err = l.svc.Store.User().QueryFirstResetSubscribeIds(ctx, plans, now)
	case 2:
		ids, err = l.svc.Store.User().QueryMonthlyResetSubscribeIds(ctx, plans, now)
	case 3:
		ids, err = l.svc.Store.User().QueryYearlyResetSubscribeIds(ctx, plans, now)
	}
	if err != nil {
		return 0, err
	}
	affected := 0
	for offset := 0; offset < len(ids); offset += 500 {
		var changed []*user.Subscribe
		err := l.svc.Store.InTx(ctx, func(store repository.Store) error {
			var err error
			changed, err = store.User().ResetSubscribeTrafficByIds(ctx, ids[offset:min(offset+500, len(ids))], now)
			if err != nil {
				return err
			}
			for _, subscription := range changed {
				entry := log.ResetSubscribe{Type: log.ResetSubscribeTypeAuto, UserId: subscription.UserId, Timestamp: now.UnixMilli()}
				content, err := entry.Marshal()
				if err != nil {
					return err
				}
				if err := store.Log().Insert(ctx, &log.SystemLog{Type: log.TypeResetSubscribe.Uint8(), ObjectID: subscription.Id, Date: now.Format(time.DateOnly), Content: string(content)}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return affected, err
		}
		affected += len(changed)
		planIDs := make(map[int64]struct{})
		for _, subscription := range changed {
			planIDs[subscription.SubscribeId] = struct{}{}
		}
		for planID := range planIDs {
			if err := l.svc.Store.Subscribe().ClearCache(ctx, planID); err != nil {
				return affected, err
			}
		}
	}
	return affected, nil
}

func (l *ResetTrafficLogic) getRetryCount(ctx context.Context) int {
	countStr, err := l.svc.Redis.Get(ctx, retryCountKey).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return 0 // No retry count found, start with 0
		}
		logging.Sugar(logging.ModuleTraffic).Warnw("traffic reset retry count read failed", logging.Err(err))
		return 0
	}

	count, err := strconv.Atoi(countStr)
	if err != nil {
		logging.Sugar(logging.ModuleTraffic).Warnw("traffic reset retry count invalid", zap.String("retry_count", countStr))
		return 0
	}

	return count
}

// setRetryCount sets the retry count in Redis
func (l *ResetTrafficLogic) setRetryCount(ctx context.Context, count int) {
	err := l.svc.Redis.Set(ctx, retryCountKey, count, 24*time.Hour).Err()
	if err != nil {
		logging.Sugar(logging.ModuleTraffic).Warnw("traffic reset retry count write failed",
			zap.Int("retry_count", count),
			logging.Err(err),
		)
	}
}

// clearRetryCount removes the retry count from Redis
func (l *ResetTrafficLogic) clearRetryCount(ctx context.Context) {
	err := l.svc.Redis.Del(ctx, retryCountKey).Err()
	if err != nil {
		logging.Sugar(logging.ModuleTraffic).Warnw("traffic reset retry count clear failed", logging.Err(err))
	}
}

// isRetryableError determines if an error is retryable
func (l *ResetTrafficLogic) isRetryableError(err error) bool {
	if err == nil {
		return false
	}

	errorMessage := strings.ToLower(err.Error())

	// Network and connection errors (retryable)
	retryableErrors := []string{
		"connection refused",
		"connection reset",
		"connection timeout",
		"network",
		"timeout",
		"dial",
		"context deadline exceeded",
		"temporary failure",
		"server error",
		"service unavailable",
		"internal server error",
		"database is locked",
		"too many connections",
		"deadlock",
		"lock wait timeout",
	}

	// Database constraint errors (non-retryable)
	nonRetryableErrors := []string{
		"foreign key constraint",
		"unique constraint",
		"check constraint",
		"not null constraint",
		"invalid input syntax",
		"column does not exist",
		"table does not exist",
		"permission denied",
		"access denied",
		"authentication failed",
		"invalid credentials",
	}

	// Check for non-retryable errors first
	for _, nonRetryable := range nonRetryableErrors {
		if strings.Contains(errorMessage, nonRetryable) {
			return false
		}
	}

	// Check for retryable errors
	for _, retryable := range retryableErrors {
		if strings.Contains(errorMessage, retryable) {
			return true
		}
	}

	// Unknown errors are retried: the internal budget is bounded and the
	// outcome is a single error record when it runs out.
	return true
}

// clearCache clears the reset traffic cache
// Uses an independent background context with a per-item timeout so that a
// long-running parent context deadline (e.g. asynq task timeout) does not
// cause cache/log operations to fail mid-way through large batches.
func (l *ResetTrafficLogic) clearCache(_ context.Context, list []*user.Subscribe) {
	if len(list) != 0 {
		subs := make(map[int64]bool)

		for _, sub := range list {
			if sub.SubscribeId > 0 {
				if _, ok := subs[sub.SubscribeId]; !ok {
					subs[sub.SubscribeId] = true
				}
			}
			// Insert traffic reset log
			l.insertLog(sub.Id, sub.UserId)
		}

		for sub := range subs {
			subCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if err := l.svc.Store.Subscribe().ClearCache(subCtx, sub); err != nil {
				logging.Sugar(logging.ModuleTraffic).Warnw("traffic reset subscription cache clear failed",
					zap.Int64("subscribe_id", sub),
					logging.Err(err),
				)
			}
			cancel()
		}
	}
}

// insertLog inserts a reset traffic log entry using an independent background
// context so that asynq task deadline does not cancel log writes mid-batch.
func (l *ResetTrafficLogic) insertLog(subId, userId int64) {
	trafficLog := log.ResetSubscribe{
		Type:      log.ResetSubscribeTypeAuto,
		UserId:    userId,
		Timestamp: time.Now().UnixMilli(),
	}
	content, _ := trafficLog.Marshal()
	logCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := l.svc.Store.Log().Insert(logCtx, &log.SystemLog{
		Type:     log.TypeResetSubscribe.Uint8(),
		ObjectID: subId,
		Date:     time.Now().Format(time.DateOnly),
		Content:  string(content),
	}); err != nil {
		logging.Sugar(logging.ModuleTraffic).Warnw("traffic reset log insert failed",
			zap.Int64("user_subscribe_id", subId),
			logging.Err(err),
		)
	}
}
