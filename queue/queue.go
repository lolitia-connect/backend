package queue

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/queue/handler"
	"github.com/perfect-panel/server/queue/types"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// retryBackoffLimit bounds exponential retry backoff. The library default grows
// to days for the 20+ retry budgets some tasks carry, which turns a waiting task
// into a record nobody reads weeks later.
const retryBackoffLimit = 30 * time.Minute

// coreTaskTypes identifies tasks whose final failure means money, access or
// entitlements are wrong. Their exhausted retries are errors that page someone;
// every other task type only produces a warning trend.
var coreTaskTypes = map[string]struct{}{
	types.ForthwithActivateOrder: {},
	types.DeferCloseOrder:        {},
	types.ForthwithQuotaTask:     {},
}

type Service struct {
	svc     *svc.ServiceContext
	server  *asynq.Server
	mu      sync.Mutex
	stopped bool
	done    chan struct{}
}

func NewService(svc *svc.ServiceContext) *Service {
	return &Service{
		svc:    svc,
		server: initService(svc),
		done:   make(chan struct{}),
	}
}

func (m *Service) Start() {
	if err := m.Run(); err != nil {
		panic(err)
	}
}

func (m *Service) Run() error {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return nil
	}
	logger := logging.NamedLogger(logging.ModuleAsynq)
	logger.Info("consumer service starting", zap.Int("concurrency", 20))
	mux := asynq.NewServeMux()
	// register tasks
	handler.RegisterHandlers(mux, m.svc)
	err := m.server.Start(mux)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	<-m.done
	return nil
}

func (m *Service) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return
	}
	m.stopped = true
	logging.NamedLogger(logging.ModuleAsynq).Info("consumer service stopping")
	m.server.Shutdown()
	close(m.done)
}

func initService(svc *svc.ServiceContext) *asynq.Server {
	return asynq.NewServer(
		asynq.RedisClientOpt{Addr: svc.Config.Redis.Host, Password: svc.Config.Redis.Pass, DB: 5},
		asynq.Config{
			Logger:         logging.NewAsynqLogger(),
			ErrorHandler:   asynq.ErrorHandlerFunc(handleTaskError),
			RetryDelayFunc: retryDelay,
			IsFailure: func(err error) bool {
				// IsFailure only feeds the queue failure counters; the single
				// structured record is written in handleTaskError.
				return err != nil
			},
			Concurrency:     20,
			ShutdownTimeout: 8 * time.Second,
		},
	)
}

// retryDelay keeps the library's exponential backoff but caps it so a task that
// keeps failing is retried at most every retryBackoffLimit.
func retryDelay(retryCount int, err error, task *asynq.Task) time.Duration {
	delay := asynq.DefaultRetryDelayFunc(retryCount, err, task)
	if delay > retryBackoffLimit {
		return retryBackoffLimit
	}
	return delay
}

// handleTaskError is the single place a task failure is recorded. Task logic
// wraps errors with fmt.Errorf("...: %w", err) and returns them without logging,
// so one failure produces exactly one record.
func handleTaskError(ctx context.Context, task *asynq.Task, err error) {
	if err == nil || task == nil {
		return
	}
	taskType := task.Type()
	taskID, _ := asynq.GetTaskID(ctx)
	retried, _ := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)
	_, core := coreTaskTypes[taskType]

	fields := []zap.Field{
		zap.String("task_type", taskType),
		zap.String("task_id", taskID),
		zap.Int("retry_count", retried),
		zap.Int("max_retry", maxRetry),
		logging.Err(err),
	}
	logger := logging.NamedLogger(logging.ModuleAsynq)

	switch {
	case logging.ShuttingDown():
		logger.Debug("task interrupted by shutdown", fields...)
	case errors.Is(err, asynq.RevokeTask):
		logger.Debug("task revoked", fields...)
	case isLeaseExpired(err):
		// The worker stopped renewing the task lease (process stall, broker
		// outage), so the failure belongs to the worker, not the task. asynq
		// retries it on its own while budget is left; an exhausted budget here
		// means the stall hit the last attempt, not that the task keeps failing.
		logger.Warn("task lease expired", fields...)
	case errors.Is(err, asynq.SkipRetry):
		// Terminal by design: more attempts cannot change the outcome.
		logger.Log(terminalSkipLevel(err, core), "task stopped without retry", fields...)
	case retried >= maxRetry:
		if core {
			logger.Error("task retries exhausted", fields...)
		} else {
			logger.Warn("task retries exhausted", fields...)
		}
	default:
		logger.Debug("task attempt failed", fields...)
	}
}

// leaseExpiredMessage is the text asynq reports when a worker could not renew
// its lease. The library keeps the error unexported, so the text is the only
// way to recognise it.
const leaseExpiredMessage = "asynq: task lease expired"

// isLeaseExpired reports whether err is asynq's lease-expired error.
func isLeaseExpired(err error) bool {
	return err != nil && err.Error() == leaseExpiredMessage
}

// terminalSkipLevel grades a deliberate stop. Business rejections are expected;
// a non-retryable infrastructure error still deserves attention.
func terminalSkipLevel(err error, core bool) zapcore.Level {
	if logging.IsBusinessError(err) {
		return zapcore.InfoLevel
	}
	if core {
		return zapcore.ErrorLevel
	}
	return zapcore.WarnLevel
}
