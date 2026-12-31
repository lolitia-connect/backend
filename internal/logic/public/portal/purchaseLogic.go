package portal

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/perfect-panel/server/ent"

	"github.com/perfect-panel/server/internal/model/order"
	"github.com/perfect-panel/server/internal/orderaudit"
	"github.com/perfect-panel/server/internal/orderflow"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/authmethod"
	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/payment"
	"github.com/perfect-panel/server/pkg/random"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/xerr"
	queue "github.com/perfect-panel/server/queue/types"
	"go.uber.org/zap"

	"github.com/hibiken/asynq"
	"github.com/pkg/errors"
)

type PurchaseLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewPurchaseLogic Purchase subscription
func NewPurchaseLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PurchaseLogic {
	return &PurchaseLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

const (
	CloseOrderTimeMinutes = 15
)

func (l *PurchaseLogic) Purchase(req *types.PortalPurchaseRequest) (resp *types.PortalPurchaseResponse, err error) {
	if req == nil || req.Quantity < 1 || req.Quantity > 1000 || len(req.Password) < 8 || len(req.Password) > 128 {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}
	req.Identifier = authmethod.CanonicalIdentifier(req.AuthType, req.Identifier)
	if req.Identifier == "" || len(req.Identifier) > 255 || (req.AuthType != authmethod.Email && req.AuthType != authmethod.Mobile) {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}
	// find user auth
	userAuth, err := l.svcCtx.Store.User().FindUserAuthMethodByOpenID(l.ctx, req.AuthType, req.Identifier)
	if err != nil && !ent.IsNotFound(err) {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find user auth error: %v", err.Error())
	}
	if userAuth != nil && userAuth.UserId != 0 {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.UserExist), "user already exists")
	}
	// find subscribe plan
	sub, err := l.svcCtx.Store.Subscribe().FindOne(l.ctx, req.SubscribeId)
	if err != nil {
		l.Logger.Debugw("subscribe query failed", zap.Int64("subscribe_id", req.SubscribeId), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find subscribe error: %v", err.Error())
	}

	// check subscribe plan stock
	if sub.Inventory == 0 {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.SubscribeOutOfStock), "subscribe out of stock")
	}

	// check subscribe plan status
	if !*sub.Sell {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.ERROR), "subscribe not sell")
	}
	var discount float64 = 1
	if sub.Discount != "" {
		var dis []types.SubscribeDiscount
		_ = json.Unmarshal([]byte(sub.Discount), &dis)
		discount = getDiscount(dis, req.Quantity)
	}
	price := sub.UnitPrice * req.Quantity
	// discount amount
	amount := int64(float64(price) * discount)
	discountAmount := price - amount

	var couponAmount int64 = 0
	// Calculate the coupon deduction
	if req.Coupon != "" {
		couponInfo, err := l.svcCtx.Store.Coupon().FindOneByCode(l.ctx, req.Coupon)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, errors.Wrapf(xerr.NewErrCode(xerr.CouponNotExist), "coupon not found")
			}
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find coupon error: %v", err.Error())
		}
		if err := ensureCouponEnabled(couponInfo); err != nil {
			return nil, err
		}
		if err := orderflow.CheckCouponRegistration(couponInfo, time.Time{}); err != nil {
			return nil, err
		}
		if couponInfo.Count != 0 && couponInfo.Count <= couponInfo.UsedCount {
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.CouponInsufficientUsage), "coupon used")
		}
		// Check expiration time
		expireTime := time.Unix(couponInfo.ExpireTime, 0)
		if time.Now().After(expireTime) {
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.CouponExpired), "coupon expired")
		}

		couponSub := tool.StringToInt64Slice(couponInfo.Subscribe)
		if len(couponSub) > 0 && !tool.Contains(couponSub, req.SubscribeId) {
			return nil, errors.Wrapf(xerr.NewErrCode(xerr.CouponNotApplicable), "coupon not match")
		}

		couponAmount = calculateCoupon(amount, couponInfo)
	}
	// Calculate the handling fee
	amount -= couponAmount
	// find payment method
	paymentConfig, err := l.svcCtx.Store.Payment().FindOne(l.ctx, req.Payment)
	if err != nil {
		l.Logger.Debugw("payment method query failed", zap.Int64("payment_id", req.Payment), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.PaymentMethodNotFound), "find payment method error: %v", err.Error())
	}

	if payment.ParsePlatform(paymentConfig.Platform) == payment.Balance {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.PaymentMethodNotFound), "balance error")
	}

	feeAmount, err := paymentConfig.HandlingFee(amount)
	if err != nil {
		return nil, err
	}
	// create order
	checkoutToken := orderflow.GuestCheckoutToken(l.ctx)
	if checkoutToken == "" {
		checkoutToken = random.KeyNew(32, 1)
	}
	orderInfo := &order.Order{
		OrderNo:           tool.GenerateTradeNo(),
		Type:              1,
		Quantity:          req.Quantity,
		Price:             price,
		Amount:            amount + feeAmount,
		Discount:          discountAmount,
		GiftAmount:        0,
		Coupon:            req.Coupon,
		CouponDiscount:    couponAmount,
		PaymentId:         req.Payment,
		Method:            paymentConfig.Platform,
		FeeAmount:         feeAmount,
		Status:            1,
		IsNew:             true,
		SubscribeId:       req.SubscribeId,
		GuestAuthType:     req.AuthType,
		GuestIdentifier:   req.Identifier,
		GuestPasswordHash: tool.EncodePassWord(req.Password),
		GuestInviteCode:   req.InviteCode,
	}
	// The durable half of the guest checkout capability. Only the caller ever
	// holds the token itself, so the order row can prove a later status query
	// or session exchange came from the creator.
	orderInfo.GuestCheckoutTokenHash = constant.CheckoutTokenHash(checkoutToken)
	orderflow.ApplyIdempotency(l.ctx, orderInfo)
	// save order
	err = l.svcCtx.Store.InTx(l.ctx, func(store repository.Store) error {
		// V2 creation replays have a shorter authorization window than fulfillment.
		if orderInfo.IdempotencyKey != "" {
			replay := constant.TemporaryOrderInfo{
				OrderNo: orderInfo.OrderNo, AuthType: req.AuthType, Identifier: req.Identifier,
				PasswordHash: orderInfo.GuestPasswordHash,
			}
			content, err := replay.Marshal()
			if err != nil {
				return err
			}
			if err := l.svcCtx.Redis.Set(l.ctx, fmt.Sprintf(constant.TempOrderCacheKey, orderInfo.OrderNo), content, 24*time.Hour).Err(); err != nil {
				return err
			}
		}
		l.Logger.Debugw("guest order created", zap.String("order_no", orderInfo.OrderNo))

		// Decrease subscribe plan stock
		if err := store.Subscribe().ReserveInventory(l.ctx, sub.Id); err != nil {
			return err
		}
		if err := orderflow.ReserveCoupon(l.ctx, store, orderInfo, nil); err != nil {
			return err
		}

		// save guest order
		if err = store.Order().Insert(l.ctx, orderInfo); err != nil {
			return err
		}
		return orderaudit.InsertCreated(l.ctx, store.Log(), orderInfo, orderaudit.SourceGuest)
	})
	if err != nil {
		l.Logger.Debugw("guest order transaction failed", zap.String("order_no", orderInfo.OrderNo), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.ERROR), "transaction error: %v", err.Error())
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
	resp = &types.PortalPurchaseResponse{OrderNo: orderInfo.OrderNo, CheckoutToken: checkoutToken}
	return resp, nil
}
