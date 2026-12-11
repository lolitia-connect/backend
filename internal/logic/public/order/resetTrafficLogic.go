package order

import (
	"context"
	"encoding/json"
	"time"

	"github.com/perfect-panel/server/internal/model/log"
	"github.com/perfect-panel/server/internal/orderaudit"
	"github.com/perfect-panel/server/internal/orderflow"
	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/xerr"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/order"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/tool"
	queue "github.com/perfect-panel/server/queue/types"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type ResetTrafficLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Reset traffic
func NewResetTrafficLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResetTrafficLogic {
	return &ResetTrafficLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ResetTrafficLogic) ResetTraffic(req *types.ResetTrafficOrderRequest) (resp *types.ResetTrafficOrderResponse, err error) {
	store := l.svcCtx.Store
	u, ok := l.ctx.Value(constant.CtxKeyUser).(*user.User)
	if !ok {
		zap.S().Debugw("traffic reset request rejected", zap.String("reason", "request has no authenticated user"))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidAccess), "Invalid Access")
	}
	// find user subscription
	userSubscribe, err := store.User().FindOneUserSubscribe(l.ctx, req.UserSubscribeID)
	if ent.IsNotFound(err) {
		return nil, xerr.NewErrCode(xerr.InvalidAccess)
	}
	if err != nil {
		l.Logger.Debugw("user subscribe query failed", zap.Int64("user_subscribe_id", req.UserSubscribeID), logging.Err(err))
		return nil, errors.Wrapf(err, "find user subscribe error: %v", err.Error())
	}
	if userSubscribe == nil || userSubscribe.UserId != u.Id {
		return nil, xerr.NewErrCode(xerr.InvalidAccess)
	}
	if userSubscribe.EntitlementSource != "" {
		return nil, user.ErrProviderManaged
	}
	if userSubscribe.Subscribe == nil {
		l.Logger.Debugw("subscribe not found", zap.Int64("user_subscribe_id", req.UserSubscribeID))
		return nil, errors.New("subscribe not found")
	}
	// Check if traffic is unlimited — reset is meaningless
	if userSubscribe.TrafficUnlimited {
		return nil, errors.New("traffic reset is not available for unlimited traffic subscriptions")
	}
	amount := userSubscribe.Subscribe.Replacement
	walletInfo, err := store.Wallet().FindOne(l.ctx, u.Id)
	if err != nil {
		l.Logger.Debugw("wallet query failed", zap.Int64("user_id", u.Id), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find wallet error: %v", err.Error())
	}
	var deductionAmount int64
	// Check wallet deduction amount
	if walletInfo.GiftAmount > 0 {
		deductionAmount, amount = walletInfo.Reserve(amount)
	}
	// find payment method
	payment, err := store.Payment().FindOne(l.ctx, req.Payment)
	if ent.IsNotFound(err) {
		return nil, xerr.NewErrCode(xerr.PaymentMethodNotFound)
	}
	if err != nil {
		l.Logger.Debugw("payment method query failed", zap.Int64("payment_id", req.Payment), logging.Err(err))
		return nil, errors.Wrapf(err, "find payment error: %v", err.Error())
	}
	feeAmount, err := payment.HandlingFee(amount)
	if err != nil {
		return nil, err
	}
	// create order
	orderInfo := order.Order{
		Id:              0,
		ParentId:        userSubscribe.OrderId,
		UserId:          u.Id,
		OrderNo:         tool.GenerateTradeNo(),
		Type:            3,
		Price:           userSubscribe.Subscribe.Replacement,
		Amount:          amount + feeAmount,
		GiftAmount:      deductionAmount,
		FeeAmount:       feeAmount,
		PaymentId:       payment.Id,
		Method:          payment.Platform,
		Status:          1,
		SubscribeId:     userSubscribe.SubscribeId,
		SubscribeToken:  userSubscribe.Token,
		UserSubscribeId: userSubscribe.Id,
	}
	orderflow.ApplyIdempotency(l.ctx, &orderInfo)
	// Database transaction
	err = store.InTx(l.ctx, func(txStore repository.Store) error {
		// Reserve gift credit from a wallet read inside the transaction so a
		// concurrent order cannot spend the same balance.
		if orderInfo.GiftAmount > 0 {
			fresh, err := txStore.Wallet().FindOneForUpdate(l.ctx, u.Id)
			if err != nil {
				return err
			}
			if fresh.GiftAmount < orderInfo.GiftAmount {
				return errors.Wrapf(xerr.NewErrCode(xerr.InsufficientBalance), "insufficient gift balance")
			}
			fresh.GiftAmount -= orderInfo.GiftAmount
			if err := txStore.Wallet().UpdateBalanceFields(l.ctx, fresh); err != nil {
				l.Logger.Debugw("wallet update failed", zap.Int64("user_id", u.Id), logging.Err(err))
				return err
			}
			// create deduction record
			giftLog := log.Gift{
				Type:        log.GiftTypeReduce,
				OrderNo:     orderInfo.OrderNo,
				SubscribeId: 0,
				Amount:      orderInfo.GiftAmount,
				Balance:     fresh.GiftAmount,
				Remark:      "Renewal order deduction",
				Timestamp:   time.Now().UnixMilli(),
			}
			content, _ := giftLog.Marshal()

			if err = txStore.Log().Insert(l.ctx, &log.SystemLog{
				Type:     log.TypeGift.Uint8(),
				Date:     time.Now().Format(time.DateOnly),
				ObjectID: u.Id,
				Content:  string(content),
			}); err != nil {
				l.Logger.Debugw("order gift log insert failed", zap.String("order_no", orderInfo.OrderNo), logging.Err(err))
				return err
			}
		}
		// insert order
		if err = txStore.Order().Insert(l.ctx, &orderInfo); err != nil {
			return err
		}
		return orderaudit.InsertCreated(l.ctx, txStore.Log(), &orderInfo, orderaudit.SourceUser)
	})
	if err != nil {
		if !xerr.IsRejection(err) {
			l.Logger.Debugw("order transaction failed", zap.String("order_no", orderInfo.OrderNo), logging.Err(err))
		}
		return nil, errors.Wrapf(err, "insert order error: %v", err.Error())
	}
	// Deferred task
	payload := queue.DeferCloseOrderPayload{
		OrderNo: orderInfo.OrderNo,
	}
	val, err := json.Marshal(payload)
	if err != nil {
		l.Logger.Warnw("close order payload marshal failed", zap.String("order_no", orderInfo.OrderNo), logging.Err(err))
	}
	task := asynq.NewTask(queue.DeferCloseOrder, val, asynq.MaxRetry(5))
	taskInfo, err := l.svcCtx.Queue.Enqueue(task, asynq.ProcessIn(CloseOrderTimeMinutes*time.Minute))
	if err != nil {
		l.Logger.Warnw("close order enqueue failed", zap.String("order_no", orderInfo.OrderNo), logging.Err(err))
	} else {
		l.Logger.Debugw("close order enqueued", zap.String("order_no", orderInfo.OrderNo), zap.String("task_id", taskInfo.ID))
	}
	return &types.ResetTrafficOrderResponse{
		OrderNo: orderInfo.OrderNo,
	}, nil
}
