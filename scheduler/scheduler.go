package scheduler

import (
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/queue/types"
)

type Service struct {
	svc     *svc.ServiceContext
	server  *asynq.Scheduler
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
	logger := logging.NamedLogger(logging.ModuleScheduler)
	logger.Info("scheduler service starting")
	// The next tick re-runs this flush, so a failed run must not also retry.
	if _, err := m.server.Register("@every 30s", asynq.NewTask(types.SchedulerFlushTraffic, nil), asynq.MaxRetry(0)); err != nil {
		m.mu.Unlock()
		return err
	}
	// Schedule the periodic jobs. Registration failures are configuration bugs
	// that must surface once at startup, not on every tick.
	registrations := []struct {
		spec  string
		task  *asynq.Task
		opts  []asynq.Option
		label string
	}{
		// every 60 seconds; the next tick is the retry, so a failed run must not
		// also retry and accumulate a "retry exhausted" record.
		{"@every 60s", asynq.NewTask(types.SchedulerCheckSubscription, nil), []asynq.Option{asynq.MaxRetry(0)}, types.SchedulerCheckSubscription},
		// every day at 00:30; the handler owns its retry budget (delayed
		// re-enqueue), so only lock/Redis failures reach the queue retry.
		{"30 0 * * *", asynq.NewTask(types.SchedulerResetTraffic, nil), []asynq.Option{asynq.MaxRetry(3)}, types.SchedulerResetTraffic},
		// every day at 00:00
		{"0 0 * * *", asynq.NewTask(types.SchedulerTrafficStat, nil), []asynq.Option{asynq.MaxRetry(3)}, types.SchedulerTrafficStat},
		// every day at 01:00
		{"0 1 * * *", asynq.NewTask(types.SchedulerExchangeRate, nil), []asynq.Option{asynq.MaxRetry(3)}, types.SchedulerExchangeRate},
		// every hour
		{"@every 6h", asynq.NewTask(types.SchedulerRecalculateGroup, nil), []asynq.Option{asynq.MaxRetry(2)}, types.SchedulerRecalculateGroup},
		// Every 5 seconds: this is both the retry path for a failed publish and
		// the recovery path for events written while the queue was unavailable,
		// so the next tick is the retry and the task itself must not retry.
		{"@every 5s", asynq.NewTask(types.PublishOrderEvents, nil), []asynq.Option{asynq.MaxRetry(0)}, types.PublishOrderEvents},
		// Every minute; the next pass is the retry.
		{"@every 1m", asynq.NewTask(types.RecoverStripeOrders, nil), []asynq.Option{asynq.Unique(time.Minute), asynq.MaxRetry(0)}, types.RecoverStripeOrders},
		// every day at 03:30
		{"30 3 * * *", asynq.NewTask(types.CleanupOrderEvents, nil), []asynq.Option{asynq.MaxRetry(2)}, types.CleanupOrderEvents},
	}
	for _, registration := range registrations {
		if _, err := m.server.Register(registration.spec, registration.task, registration.opts...); err != nil {
			logger.Error("scheduler task registration failed",
				zap.String("task_type", registration.label),
				zap.String("cron", registration.spec),
				logging.Err(err),
			)
		}
	}

	err := m.server.Start()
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
	logging.NamedLogger(logging.ModuleScheduler).Info("scheduler service stopping")
	m.server.Shutdown()
	close(m.done)
}

func initService(svc *svc.ServiceContext) *asynq.Scheduler {
	// Use the process-local timezone so scheduled tasks fire on the same
	// day boundary that the business logic computes with (everything else in
	// the backend uses time.Local). A hardcoded Asia/Shanghai location here
	// made cron tasks fire at Shanghai midnight while the logic derived
	// "yesterday"/"today" from time.Local, so on servers in another timezone
	// the daily traffic archive and the console disagreed by a day.
	return asynq.NewScheduler(
		asynq.RedisClientOpt{Addr: svc.Config.Redis.Host, Password: svc.Config.Redis.Pass, DB: 5},
		&asynq.SchedulerOpts{
			Location: time.Local,
			Logger:   logging.NewAsynqLogger(),
		},
	)
}
