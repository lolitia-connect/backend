package order

import (
	"context"
	"encoding/json"
	"time"

	"github.com/perfect-panel/server/ent"

	"github.com/perfect-panel/server/internal/model/log"
	"github.com/perfect-panel/server/internal/orderaudit"
	"github.com/perfect-panel/server/internal/orderflow"
	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/logging"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/model/order"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/xerr"
	queue "github.com/perfect-panel/server/queue/types"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type RenewalLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewRenewalLogic creates a new renewal logic instance for subscription renewal operations
func NewRenewalLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RenewalLogic {
	return &RenewalLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Renewal processes subscription renewal orders including discount calculation,
// coupon validation, gift amount deduction, fee calculation, and order creation
func (l *RenewalLogic) Renewal(req *types.RenewalOrderRequest) (resp *types.RenewalOrderResponse, err error) {
	store := l.svcCtx.Store
	u, ok := l.ctx.Value(constant.CtxKeyUser).(*user.User)
	if !ok {
		zap.S().Debugw("request rejected", zap.String("reason", "request has no authenticated user"))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidAccess), "Invalid Access")
	}
	if req.Quantity <= 0 {
		l.Logger.Debugw("order quantity normalized", zap.Int("quantity", 1))
		req.Quantity = 1
	}

	// Validate quantity limit
	if req.Quantity > MaxQuantity {
		l.Logger.Debugw("quantity exceeds maximum limit", zap.Any("quantity", req.Quantity), zap.Any("max", MaxQuantity))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidParams), "quantity exceeds maximum limit of %d", MaxQuantity)
	}

	orderNo := tool.GenerateTradeNo()
	// find user subscribe
	userSubscribe, err := store.User().FindOneUserSubscribe(l.ctx, req.UserSubscribeID)
	if ent.IsNotFound(err) {
		return nil, xerr.NewErrCode(xerr.InvalidAccess)
	}
	if err != nil {
		l.Logger.Debugw("user subscription lookup failed", zap.Int64("user_subscribe_id", req.UserSubscribeID), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find user subscribe error: %v", err.Error())
	}
	// find subscription
	if userSubscribe == nil || userSubscribe.UserId != u.Id {
		return nil, xerr.NewErrCode(xerr.InvalidAccess)
	}
	if userSubscribe.EntitlementSource != "" {
		return nil, user.ErrProviderManaged
	}
	sub, err := store.Subscribe().FindOne(l.ctx, userSubscribe.SubscribeId)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, xerr.NewErrCode(xerr.SubscribeNotAvailable)
		}
		l.Logger.Debugw("subscribe query failed", zap.Int64("subscribe_id", userSubscribe.SubscribeId), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find subscribe error: %v", err.Error())
	}
	// check subscribe plan status
	if !*sub.Sell {
		return nil, errors.Wrap(xerr.NewErrCode(xerr.SubscribeNotAvailable), "subscribe not sell")
	}
	var discount float64 = 1
	if sub.Discount != "" {
		var dis []types.SubscribeDiscount
		_ = json.Unmarshal([]byte(sub.Discount), &dis)
		discount = getDiscount(dis, req.Quantity)
	}
	price := sub.UnitPrice * req.Quantity
	amount := int64(float64(price) * discount)
	discountAmount := price - amount

	// Validate amount to prevent overflow
	if amount > MaxOrderAmount {
		l.Logger.Debugw("order amount exceeds maximum limit",
			zap.Any("amount", amount),
			zap.Any("max", MaxOrderAmount),
			zap.Any("user_id", u.Id),
			zap.Any("subscribe_id", sub.Id))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidParams), "order amount exceeds maximum limit")
	}

	var coupon int64 = 0
	if req.Coupon != "" {
		couponInfo, err := store.Coupon().FindOneByCode(l.ctx, req.Coupon)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, errors.Wrapf(xerr.NewErrCode(xerr.CouponNotExist), "coupon not found")
			}
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find coupon error: %v", err.Error())
		}
		if err := ensureCouponEnabled(couponInfo); err != nil {
			return nil, err
		}
		if err := orderflow.CheckCouponRegistration(couponInfo, u.CreatedAt); err != nil {
			return nil, err
		}
		if couponInfo.Count != 0 && couponInfo.Count <= couponInfo.UsedCount {
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.CouponInsufficientUsage), "coupon used")
		}
		couponSub := tool.StringToInt64Slice(couponInfo.Subscribe)

		if len(couponSub) > 0 && !tool.Contains(couponSub, sub.Id) {
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.CouponNotApplicable), "coupon not match")
		}
		count, err := store.Order().CountUserCouponUsage(l.ctx, u.Id, req.Coupon)
		if err != nil {
			l.Logger.Debugw("coupon query failed", zap.Int64("user_id", u.Id), logging.Err(err))
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find coupon error: %v", err.Error())
		}
		if couponInfo.UserLimit > 0 && count >= couponInfo.UserLimit {
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.CouponInsufficientUsage), "coupon limit exceeded")
		}
		coupon = calculateCoupon(amount, couponInfo)
	}
	payment, err := store.Payment().FindOne(l.ctx, req.Payment)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, xerr.NewErrCode(xerr.PaymentMethodNotFound)
		}
		l.Logger.Debugw("payment method query failed", zap.Int64("payment_id", req.Payment), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find payment error: %v", err.Error())
	}
	amount -= coupon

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

	feeAmount, err := payment.HandlingFee(amount)
	if err != nil {
		return nil, err
	}

	amount += feeAmount

	// Final validation after adding fee
	if amount > MaxOrderAmount {
		l.Logger.Debugw("final order amount exceeds maximum limit after fee",
			zap.Any("amount", amount),
			zap.Any("max", MaxOrderAmount),
			zap.Any("user_id", u.Id))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.InvalidParams), "order amount exceeds maximum limit")
	}

	// create order
	orderInfo := order.Order{
		UserId:          u.Id,
		ParentId:        userSubscribe.OrderId,
		OrderNo:         orderNo,
		Type:            2,
		Quantity:        req.Quantity,
		Price:           price,
		Amount:          amount,
		GiftAmount:      deductionAmount,
		Discount:        discountAmount,
		Coupon:          req.Coupon,
		CouponDiscount:  coupon,
		PaymentId:       payment.Id,
		Method:          payment.Platform,
		FeeAmount:       feeAmount,
		Status:          1,
		SubscribeId:     userSubscribe.SubscribeId,
		SubscribeToken:  userSubscribe.Token,
		UserSubscribeId: userSubscribe.Id,
	}
	orderflow.ApplyIdempotency(l.ctx, &orderInfo)
	// Database transaction
	err = store.InTx(l.ctx, func(txStore repository.Store) error {
		fresh, err := txStore.Wallet().FindOneForUpdate(l.ctx, u.Id)
		if err != nil {
			return err
		}
		// Reserve gift credit from a wallet read inside the transaction so a
		// concurrent order cannot spend the same balance.
		if orderInfo.GiftAmount > 0 {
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

			if err := txStore.Log().Insert(l.ctx, &log.SystemLog{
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
		if err := orderflow.ReserveCoupon(l.ctx, txStore, &orderInfo, u); err != nil {
			return err
		}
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
	return &types.RenewalOrderResponse{
		OrderNo: orderInfo.OrderNo,
	}, nil
}
