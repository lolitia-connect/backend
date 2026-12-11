package order

import (
	"context"
	"encoding/json"
	"time"

	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/xerr"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/model/order"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/orderaudit"
	"github.com/perfect-panel/server/internal/orderflow"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/tool"
	queue "github.com/perfect-panel/server/queue/types"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type RechargeLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Recharge
func NewRechargeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RechargeLogic {
	return &RechargeLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RechargeLogic) Recharge(req *types.RechargeOrderRequest) (resp *types.RechargeOrderResponse, err error) {
	store := l.svcCtx.Store
	u, ok := l.ctx.Value(constant.CtxKeyUser).(*user.User)
	if !ok {
		zap.S().Debugw("request rejected", zap.String("reason", "request has no authenticated user"))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidAccess), "Invalid Access")
	}

	// Validate recharge amount
	if req.Amount <= 0 {
		l.Logger.Debugw("invalid recharge amount", zap.Any("user_id", u.Id))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidParams), "recharge amount must be greater than 0")
	}

	if req.Amount > MaxRechargeAmount {
		l.Logger.Debugw("recharge amount exceeds maximum limit",
			zap.Any("amount", req.Amount),
			zap.Any("max", MaxRechargeAmount),
			zap.Any("user_id", u.Id))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidParams), "recharge amount exceeds maximum limit")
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
	// Calculate the handling fee
	feeAmount, err := payment.HandlingFee(req.Amount)
	if err != nil {
		return nil, err
	}
	totalAmount := req.Amount + feeAmount

	// Validate total amount after adding fee
	if totalAmount > MaxOrderAmount {
		l.Logger.Debugw("total amount exceeds maximum limit after fee",
			zap.Any("amount", totalAmount),
			zap.Any("max", MaxOrderAmount),
			zap.Any("user_id", u.Id))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidParams), "total amount exceeds maximum limit")
	}

	// query user is new purchase or renewal
	isNew, err := store.Order().IsUserEligibleForNewOrder(l.ctx, u.Id)
	if err != nil {
		l.Logger.Debugw("wallet query failed", zap.Int64("user_id", u.Id), logging.Err(err))
		return nil, errors.Wrapf(err, "query user error: %v", err.Error())
	}
	orderInfo := order.Order{
		UserId:    u.Id,
		OrderNo:   tool.GenerateTradeNo(),
		Type:      4,
		Price:     req.Amount,
		Amount:    totalAmount,
		FeeAmount: feeAmount,
		PaymentId: payment.Id,
		Method:    payment.Platform,
		Status:    1,
		IsNew:     isNew,
	}
	orderflow.ApplyIdempotency(l.ctx, &orderInfo)
	// The order and its audit trail are one atomic billing operation.
	err = store.InTx(l.ctx, func(txStore repository.Store) error {
		if e := txStore.Order().Insert(l.ctx, &orderInfo); e != nil {
			return e
		}
		return orderaudit.InsertCreated(l.ctx, txStore.Log(), &orderInfo, orderaudit.SourceUser)
	})
	if err != nil {
		l.Logger.Debugw("order insert failed", zap.String("order_no", orderInfo.OrderNo), logging.Err(err))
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
	return &types.RechargeOrderResponse{
		OrderNo: orderInfo.OrderNo,
	}, nil
}
