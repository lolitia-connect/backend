package user

import (
	"context"

	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type ToggleUserSubscribeStatusLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewToggleUserSubscribeStatusLogic Stop user subscribe
func NewToggleUserSubscribeStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ToggleUserSubscribeStatusLogic {
	return &ToggleUserSubscribeStatusLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ToggleUserSubscribeStatusLogic) ToggleUserSubscribeStatus(req *types.ToggleUserSubscribeStatusRequest) error {
	userSub, err := l.svcCtx.Store.User().FindOneSubscribe(l.ctx, req.UserSubscribeId)
	if err != nil {
		l.Logger.Debugw("find one subscribe error", zap.Any("err", err.Error()), zap.Any("user_subscribe_id", req.UserSubscribeId))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), " FindOneSubscribe error: %v", err.Error())
	}

	if userSub == nil {
		return xerr.NewErrCode(xerr.SubscribeNotAvailable)
	}
	if userSub.EntitlementSource != "" {
		return user.ErrProviderManaged
	}
	previous := userSub.Status
	switch previous {
	case 1: // active
		userSub.Status = 5 // set status to stopped
	case 5: // stopped
		userSub.Status = 1 // set status to active
	default:
		l.Logger.Debugw("user subscribe status update rejected", zap.Int64("user_subscribe_id", req.UserSubscribeId), zap.Int64("status", int64(userSub.Status)), zap.String("reason", "status is not active or stopped"))
		return errors.Wrapf(xerr.NewErrCodeMsg(xerr.ERROR, "invalid subscribe status"), "invalid user subscribe status: %d", userSub.Status)
	}

	changed, err := l.svcCtx.Store.User().CompareSubscribeStatus(l.ctx, userSub.Id, previous, userSub.Status)
	if err != nil {
		l.Logger.Debugw("user subscribe status update failed", zap.Int64("user_subscribe_id", req.UserSubscribeId), logging.Err(err))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseUpdateError), " UpdateSubscribe error: %v", err.Error())
	}
	if !changed {
		return errors.New("subscription status changed; refresh and retry")
	}

	// Clear subscribe cache
	if err = l.svcCtx.Store.Subscribe().ClearCache(l.ctx, userSub.SubscribeId); err != nil {
		l.Logger.Debugw("failed to clear subscribe cache", zap.Any("err", err.Error()), zap.Any("subscribe_id", userSub.SubscribeId))
		return errors.Wrapf(xerr.NewErrCode(xerr.ERROR), "failed to clear subscribe cache: %v", err.Error())
	}

	return nil
}
