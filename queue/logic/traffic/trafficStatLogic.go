package traffic

import (
	"context"
	"time"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/model/log"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"go.uber.org/zap"
)

type StatLogic struct {
	svc *svc.ServiceContext
}

func NewStatLogic(svc *svc.ServiceContext) *StatLogic {
	return &StatLogic{
		svc: svc,
	}
}

func (l *StatLogic) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day()-1, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	return withTrafficTaskLock(ctx, l.svc, "task:traffic:stat:"+start.Format(time.DateOnly), func(ctx context.Context) error {
		return l.processDay(ctx, start, end)
	})
}

func (l *StatLogic) processDay(ctx context.Context, start, end time.Time) error {
	now := time.Now()
	process := func(store repository.Store) error {
		// The summary is written last and committed with every ranking entry.
		completed, err := store.Log().FindFirstByDateType(ctx, start.Format(time.DateOnly), log.TypeTrafficStat.Uint8())
		if err != nil || completed != nil {
			return err
		}
		// 查询用户流量统计, 按用户和订阅分组
		userTraffic, err := store.TrafficLog().QueryUserTrafficRanking(ctx, start, end)
		if err != nil {
			return err
		}

		date := start.Format(time.DateOnly)

		userTop10 := log.UserTrafficRank{
			Rank: make(map[uint8]log.UserTraffic),
		}

		// 更新用户流量统计
		for i, trafficData := range userTraffic {
			item := log.UserTraffic{
				SubscribeId: trafficData.SubscribeId,
				UserId:      trafficData.UserId,
				Upload:      trafficData.Upload,
				Download:    trafficData.Download,
				Total:       trafficData.Total,
			}
			if i < 10 {
				userTop10.Rank[uint8(i+1)] = item
			}
			// 更新用户流量统计日志
			content, _ := item.Marshal()
			err = store.Log().Insert(ctx, &log.SystemLog{
				Type:     log.TypeSubscribeTraffic.Uint8(),
				Date:     date,
				ObjectID: item.SubscribeId,
				Content:  string(content),
			})
			if err != nil {
				return err
			}
		}

		userTop10Content, _ := userTop10.Marshal()

		// 更新用户排行榜
		err = store.Log().Insert(ctx, &log.SystemLog{
			Type:     log.TypeUserTrafficRank.Uint8(),
			Date:     date,
			ObjectID: 0, // 0表示全局用户排行榜
			Content:  string(userTop10Content),
		})
		if err != nil {
			return err
		}

		// 统计服务器流量
		serverTraffic, err := store.TrafficLog().QueryServerTrafficRanking(ctx, start, end)
		if err != nil {
			return err
		}

		serverTop10 := log.ServerTrafficRank{
			Rank: make(map[uint8]log.ServerTraffic),
		}
		for i, trafficData := range serverTraffic {
			item := log.ServerTraffic{
				ServerId: trafficData.ServerId,
				Upload:   trafficData.Upload,
				Download: trafficData.Download,
				Total:    trafficData.Total,
			}
			if i < 10 {
				serverTop10.Rank[uint8(i+1)] = item
			}
			// 更新服务器流量统计日志
			content, _ := item.Marshal()
			err = store.Log().Insert(ctx, &log.SystemLog{
				Type:     log.TypeServerTraffic.Uint8(),
				Date:     date,
				ObjectID: item.ServerId,
				Content:  string(content),
			})
			if err != nil {
				return err
			}
		}
		serverTop10Content, _ := serverTop10.Marshal()
		// 更新服务器排行榜
		err = store.Log().Insert(ctx, &log.SystemLog{
			Type:     log.TypeServerTrafficRank.Uint8(),
			Date:     date,
			ObjectID: 0, // 0表示全局服务器排行榜
			Content:  string(serverTop10Content),
		})
		if err != nil {
			return err
		}

		// traffic stat
		summary, err := store.TrafficLog().QueryTrafficSummary(ctx, start, end)
		if err != nil {
			return err
		}
		stat := log.TrafficStat{
			Upload:   summary.Upload,
			Download: summary.Download,
			Total:    summary.Upload + summary.Download,
		}

		// 更新流量统计日志
		content, _ := stat.Marshal()
		err = store.Log().Insert(ctx, &log.SystemLog{
			Type:     log.TypeTrafficStat.Uint8(),
			Date:     date,
			ObjectID: 0,
			Content:  string(content),
		})
		if err != nil {
			return err
		}

		return nil
	}

	if err := l.svc.Store.InTx(ctx, process); err != nil {
		return err
	}
	if err := enqueueTrafficLogCleanup(ctx, l.svc, end); err != nil {
		return err
	}
	logging.NamedLogger(logging.ModuleTraffic).Info("traffic statistics task completed",
		zap.String("date", start.Format(time.DateOnly)),
		logging.DurationMS(time.Since(now)),
	)
	return nil
}
