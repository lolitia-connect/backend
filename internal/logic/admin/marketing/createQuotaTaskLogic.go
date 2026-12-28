package marketing

import (
	"context"
	"strconv"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/model/task"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/xerr"
	queueType "github.com/perfect-panel/server/queue/types"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type CreateQuotaTaskLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewCreateQuotaTaskLogic Create a quota task
func NewCreateQuotaTaskLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateQuotaTaskLogic {
	return &CreateQuotaTaskLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *CreateQuotaTaskLogic) CreateQuotaTask(req *types.CreateQuotaTaskRequest) error {
	hasGift := req.GiftValue > 0 && (req.GiftType == 1 || req.GiftType == 2)
	if req.Days == 0 && !req.ResetTraffic && !hasGift {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "at least one quota action is required")
	}

	subscribeIDs, err := tool.ParsePositiveIDs(req.Subscribers)
	if err != nil {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "invalid subscribers: "+err.Error())
	}
	subIds, err := l.svcCtx.Store.User().QuerySubscribeIdsByFilter(l.ctx, &user.SubscribeFilter{
		Subscribers: subscribeIDs,
		IsActive:    req.IsActive,
		StartTime:   req.StartTime,
		EndTime:     req.EndTime,
	})
	if err != nil {
		l.Logger.Debugw("quota task subscriber lookup failed", logging.Err(err))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find subscribers error")
	}
	if len(subIds) == 0 {
		return errors.Wrapf(xerr.NewErrMsg("No subscribers found"), "no subscribers found")
	}

	scopeInfo := task.QuotaScope{
		Subscribers: subscribeIDs,
		IsActive:    req.IsActive,
		StartTime:   req.StartTime,
		EndTime:     req.EndTime,
		Objects:     subIds,
	}
	scopeBytes, _ := scopeInfo.Marshal()
	contentInfo := task.QuotaContent{
		ResetTraffic: req.ResetTraffic,
		Days:         req.Days,
		GiftType:     req.GiftType,
		GiftValue:    req.GiftValue,
	}
	contentBytes, _ := contentInfo.Marshal()
	// create task
	newTask := &task.Task{
		Type:    task.TypeQuota,
		Status:  0,
		Scope:   string(scopeBytes),
		Content: string(contentBytes),
		Total:   uint64(len(subIds)),
		Current: 0,
		Errors:  "",
	}

	if err := l.svcCtx.Store.Task().Insert(l.ctx, newTask); err != nil {
		l.Logger.Debugw("quota task insert failed", logging.Err(err))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseInsertError), "create task error")
	}

	// enqueue task
	queueTask := asynq.NewTask(queueType.ForthwithQuotaTask, []byte(strconv.FormatInt(newTask.Id, 10)), asynq.MaxRetry(3))
	if _, err := l.svcCtx.Queue.EnqueueContext(l.ctx, queueTask); err != nil {
		l.Logger.Debugw("quota task enqueue failed", logging.Err(err))
		return errors.Wrapf(xerr.NewErrCode(xerr.QueueEnqueueError), "enqueue task error")
	}
	zap.S().Infow("quota task created", zap.Int64("task_id", newTask.Id), zap.Uint64("recipient_count", newTask.Total))
	return nil
}
