package subscription

import (
	"context"
	"encoding/json"
	"time"

	queue "github.com/perfect-panel/server/queue/types"

	"go.uber.org/zap"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/tasklock"
)

type CheckSubscriptionLogic struct {
	svc *svc.ServiceContext
}

func NewCheckSubscriptionLogic(svc *svc.ServiceContext) *CheckSubscriptionLogic {
	return &CheckSubscriptionLogic{
		svc: svc,
	}
}

func (l *CheckSubscriptionLogic) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	logger := logging.Sugar(logging.ModuleSubscription)
	started := time.Now()
	lock, held, err := tasklock.Acquire(ctx, l.svc.Redis, "subscription:sweep:lock", 5*time.Minute)
	if err != nil || !held {
		return err
	}
	defer lock.Release(ctx)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := lock.KeepAlive(ctx, 5*time.Minute, cancel)
	defer stop()
	finishedCount := 0
	for _, status := range []uint8{2, 3} {
		var finished []*user.Subscribe
		err := l.svc.Store.InTx(ctx, func(store repository.Store) error {
			var selected []*user.Subscribe
			var err error
			if status == 2 {
				selected, err = store.User().FindTrafficExceededSubscribes(ctx)
			} else {
				selected, err = store.User().FindExpiredSubscribes(ctx, time.Now())
			}
			if err != nil {
				return err
			}
			finished, err = store.User().MarkSubscribesFinished(ctx, finishedSubscriptionIDs(selected), status, time.Now())
			return err
		})
		if err != nil {
			return err
		}
		finishedCount += len(finished)
		l.clearServerCache(ctx, finished...)
		if status == 2 {
			l.sendTrafficNotify(ctx, finishedSubscriptionIDs(finished))
		} else {
			l.sendExpiredNotify(ctx, finishedSubscriptionIDs(finished))
		}
	}
	logger.Infow("subscription sweep completed",
		zap.Int("finished_count", finishedCount),
		logging.DurationMS(time.Since(started)),
	)
	return nil
}

func finishedSubscriptionIDs(subscriptions []*user.Subscribe) []int64 {
	ids := make([]int64, 0, len(subscriptions))
	for _, subscription := range subscriptions {
		if subscription != nil {
			ids = append(ids, subscription.Id)
		}
	}
	return ids
}

func (l *CheckSubscriptionLogic) sendExpiredNotify(ctx context.Context, subs []int64) {
	l.notifySubscribers(ctx, subs, queue.EmailTypeExpiration, "Subscription Expired", func(sub *user.SubscribeDetails) map[string]interface{} {
		return map[string]interface{}{
			"SiteLogo":   l.svc.Config.Site.SiteLogo,
			"SiteName":   l.svc.Config.Site.SiteName,
			"ExpireDate": sub.ExpireTime.In(time.Local).Format("2006-01-02 15:04:05"),
		}
	})
}

func (l *CheckSubscriptionLogic) sendTrafficNotify(ctx context.Context, subs []int64) {
	l.notifySubscribers(ctx, subs, queue.EmailTypeTrafficExceed, "Subscription Traffic Exceed", func(*user.SubscribeDetails) map[string]interface{} {
		return map[string]interface{}{
			"SiteLogo": l.svc.Config.Site.SiteLogo,
			"SiteName": l.svc.Config.Site.SiteName,
		}
	})
}

// notifySubscribers queues one e-mail per finished subscription. Failures are
// per-recipient: the sweep already committed the state change, and failing the
// task would repeat the whole sweep on the next scheduled run.
func (l *CheckSubscriptionLogic) notifySubscribers(ctx context.Context, subs []int64, emailType, subject string, content func(*user.SubscribeDetails) map[string]interface{}) {
	logger := logging.Sugar(logging.ModuleSubscription)
	queued, failed := 0, 0
	for _, id := range subs {
		sub, err := l.svc.Store.User().FindOneUserSubscribe(ctx, id)
		if err != nil {
			failed++
			logger.Debugw("subscription notification lookup failed",
				zap.Int64("user_subscribe_id", id),
				logging.Err(err),
			)
			continue
		}
		method, err := l.svc.Store.User().FindUserAuthMethodByUserId(ctx, "email", sub.UserId)
		if err != nil {
			failed++
			logger.Debugw("subscription notification recipient lookup failed",
				zap.Int64("user_id", sub.UserId),
				logging.Err(err),
			)
			continue
		}
		encoded, err := json.Marshal(queue.SendEmailPayload{
			Type:    emailType,
			Email:   method.AuthIdentifier,
			Subject: subject,
			Content: content(sub),
		})
		if err != nil {
			failed++
			logger.Debugw("subscription notification payload marshal failed",
				zap.Int64("user_id", sub.UserId),
				logging.Err(err),
			)
			continue
		}
		if _, err := l.svc.Queue.Enqueue(asynq.NewTask(queue.ForthwithSendEmail, encoded, asynq.MaxRetry(3))); err != nil {
			failed++
			logger.Warnw("subscription notification enqueue failed",
				zap.Int64("user_id", sub.UserId),
				logging.Err(err),
			)
			continue
		}
		queued++
	}
	logger.Debugw("subscription notifications enqueued",
		zap.Int("queued", queued),
		zap.Int("failed", failed),
	)
}

func (l *CheckSubscriptionLogic) clearServerCache(ctx context.Context, userSubs ...*user.Subscribe) {
	subs := make(map[int64]bool)
	for _, sub := range userSubs {
		if _, ok := subs[sub.SubscribeId]; !ok {
			subs[sub.SubscribeId] = true
		}
	}

	for sub := range subs {
		if err := l.svc.Store.Subscribe().ClearCache(ctx, sub); err != nil {
			logging.Sugar(logging.ModuleSubscription).Warnw("subscription cache clear failed",
				zap.Int64("subscribe_id", sub),
				logging.Err(err),
			)
		}
	}
}
