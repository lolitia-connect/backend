package handler

import (
	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	groupLogic "github.com/perfect-panel/server/queue/logic/group"
	orderLogic "github.com/perfect-panel/server/queue/logic/order"
	smslogic "github.com/perfect-panel/server/queue/logic/sms"
	"github.com/perfect-panel/server/queue/logic/subscription"
	"github.com/perfect-panel/server/queue/logic/task"
	"github.com/perfect-panel/server/queue/logic/traffic"
	"github.com/perfect-panel/server/queue/types"

	emailLogic "github.com/perfect-panel/server/queue/logic/email"
	"go.uber.org/zap"
)

// RegisterHandlers wires every task type to its handler. The registration is
// logged once per task type at debug level: this runs at startup and the list is
// static, so it is diagnostic detail rather than an operational event.
func RegisterHandlers(mux *asynq.ServeMux, serverCtx *svc.ServiceContext) {
	logger := logging.NamedLogger(logging.ModuleAsynq)
	handle := func(taskType string, handler asynq.Handler) {
		mux.Handle(taskType, handler)
		logger.Debug("task handler registered", zap.String("task_type", taskType))
	}
	// Send email task
	handle(types.ForthwithSendEmail, emailLogic.NewSendEmailLogic(serverCtx))
	// Send sms task
	handle(types.ForthwithSendSms, smslogic.NewSendSmsLogic(serverCtx))
	// Defer close order task
	handle(types.DeferCloseOrder, orderLogic.NewDeferCloseOrderLogic(serverCtx))
	// Forthwith activate order task
	handle(types.ForthwithActivateOrder, orderLogic.NewActivateOrderLogic(serverCtx))
	handle(types.RecoverStripeOrders, orderLogic.RecoverStripeOrders(serverCtx))
	// Publish committed order events to Redis
	handle(types.PublishOrderEvents, orderLogic.NewPublishOrderEventsLogic(serverCtx))
	// Remove order events past the replay retention window
	handle(types.CleanupOrderEvents, orderLogic.NewCleanupOrderEventsLogic(serverCtx))

	// Forthwith traffic statistics
	handle(types.ForthwithTrafficStatistics, traffic.NewTrafficStatisticsLogic(serverCtx))
	handle(types.SchedulerFlushTraffic, traffic.NewFlushTrafficLogic(serverCtx))

	// Schedule check subscription
	handle(types.SchedulerCheckSubscription, subscription.NewCheckSubscriptionLogic(serverCtx))

	// Schedule total server data
	handle(types.SchedulerTotalServerData, traffic.NewServerDataLogic(serverCtx))

	// Schedule reset traffic
	handle(types.SchedulerResetTraffic, traffic.NewResetTrafficLogic(serverCtx))

	// ScheduledBatchSendEmail
	handle(types.ScheduledBatchSendEmail, emailLogic.NewBatchEmailLogic(serverCtx))

	// ScheduledTrafficStat
	handle(types.SchedulerTrafficStat, traffic.NewStatLogic(serverCtx))
	handle(types.CleanupTrafficLogs, traffic.NewCleanupTrafficLogsLogic(serverCtx))

	// ForthwithQuotaTask
	handle(types.ForthwithQuotaTask, task.NewQuotaTaskLogic(serverCtx))

	// SchedulerExchangeRate
	handle(types.SchedulerExchangeRate, task.NewRateLogic(serverCtx))

	// SchedulerRecalculateGroup
	groupHandler := groupLogic.NewRecalculateGroupLogic(serverCtx)
	handle(types.SchedulerRecalculateGroup, groupHandler)
	handle(types.OrderRecalculateGroup, groupHandler)
}
