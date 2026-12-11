package subscribe

import (
	"context"

	"github.com/google/uuid"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/uuidx"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"

	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"go.uber.org/zap"
)

type ResetAllSubscribeTokenLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Reset all subscribe tokens
func NewResetAllSubscribeTokenLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResetAllSubscribeTokenLogic {
	return &ResetAllSubscribeTokenLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ResetAllSubscribeTokenLogic) ResetAllSubscribeToken() (resp *types.ResetAllSubscribeTokenResponse, err error) {
	err = l.svcCtx.Store.InTx(l.ctx, func(store repository.Store) error {
		// select all active and Finished subscriptions
		list, err := store.User().FindUserSubscribesByStatus(l.ctx, 1, 2)
		if err != nil {
			zap.S().Debugw("failed to fetch subscribe list", zap.String("err", err.Error()))
			return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "Failed to fetch subscribe list: %v", err.Error())
		}
		for _, sub := range list {
			if updateErr := store.User().RotateSubscribeCredentials(l.ctx, sub.Id, sub.UserId, uuidx.SubscribeToken(""), uuid.NewString()); updateErr != nil {
				zap.S().Debugw("subscribe token update failed", zap.Int64("subscribe_id", sub.Id), logging.Err(updateErr))
				return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseUpdateError), "Failed to update subscribe token for ID %d: %v", sub.Id, updateErr.Error())
			}
		}
		return nil
	})
	if err != nil {
		return &types.ResetAllSubscribeTokenResponse{
			Success: false,
		}, err
	}

	return &types.ResetAllSubscribeTokenResponse{
		Success: true,
	}, nil
}
