package order

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	paymentnotify "github.com/perfect-panel/server/internal/logic/notify"

	"github.com/perfect-panel/server/internal/model/log"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/payment/stripe"
	"github.com/perfect-panel/server/pkg/tasklock"
	"github.com/perfect-panel/server/pkg/xerr"

	"github.com/perfect-panel/server/internal/model/order"
	"github.com/perfect-panel/server/internal/model/payment"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/payment/alipay"
	"github.com/perfect-panel/server/pkg/payment/alipayplus"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type CloseOrderLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
	expiry bool
}

// NewCloseOrderLogic Close order
func NewCloseOrderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CloseOrderLogic {
	return &CloseOrderLogic{
		Logger: logging.Sugar(logging.ModuleOrder),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// reservesPlanInventory reports whether the order took stock from a plan.
// Only a new subscription purchase does; renewals and traffic resets reference
// a plan without consuming its inventory, so closing them must not restore it.
func reservesPlanInventory(orderInfo *order.Order) bool {
	return orderInfo.Type == order.TypeSubscribe && orderInfo.SubscribeId > 0
}

func (l *CloseOrderLogic) ExpireOrder(req *types.CloseOrderRequest) error {
	l.expiry = true
	err := l.CloseOrder(req)
	if errors.Is(err, stripe.ErrPaymentProcessing) {
		return nil // The Stripe recovery scan will check again after clearing.
	}
	return err
}

func (l *CloseOrderLogic) CloseOrder(req *types.CloseOrderRequest) error {
	lock, held, err := tasklock.Acquire(l.ctx, l.svcCtx.Redis, "order-checkout:"+req.OrderNo, 2*time.Minute)
	if err != nil {
		return err
	}
	if !held {
		// A checkout holds the order. Its outcome decides whether this close
		// may proceed, so this is a waiting state rather than a failure.
		return fmt.Errorf("%w: order checkout is in progress", ErrClosePending)
	}
	defer lock.Release(l.ctx)
	ctx, cancel := context.WithCancelCause(l.ctx)
	defer cancel(nil)
	stop := lock.KeepAlive(ctx, 2*time.Minute, cancel)
	defer stop()
	l.ctx = ctx
	store := l.svcCtx.Store
	// Find order information by order number
	orderInfo, err := store.Order().FindOneByOrderNo(l.ctx, req.OrderNo)
	if err != nil {
		l.Logger.Debugw("close order lookup failed",
			zap.String("order_no", req.OrderNo),
			logging.Err(err),
		)
		return err
	}
	if orderInfo == nil {
		return fmt.Errorf("order not found: %w", xerr.NewErrCode(xerr.OrderNotExist))
	}
	if orderInfo.Status == order.StatusPaid {
		return paymentnotify.EnqueuePaidOrder(l.ctx, l.svcCtx, orderInfo.OrderNo)
	}
	// If the order status is not 1, it means that the order has been closed or paid
	if orderInfo.Status != 1 {
		l.Logger.Debugw("close order skipped",
			zap.String("order_no", req.OrderNo),
			zap.Int("status", int(orderInfo.Status)),
		)
		return nil
	}

	// Only a new subscription purchase reserves plan inventory. Renewals and
	// traffic resets also reference a plan, but they never consume its stock, so
	// closing one must not hand stock back that was never taken.
	if err := l.closeGateway(orderInfo); err != nil {
		if errors.Is(err, errPaymentRecovered) {
			return nil
		}
		if errors.Is(err, ErrClosePending) {
			// The gateway answered "not yet": a normal waiting state of a pending
			// order. The deferred task re-checks later; the request path keeps
			// returning the gateway verdict unchanged.
			l.Logger.Debugw("close order waiting for gateway",
				zap.String("order_no", orderInfo.OrderNo),
				logging.Err(err),
			)
			return err
		}
		return err
	}

	err = store.InTx(l.ctx, func(txStore repository.Store) error {
		current, err := txStore.Order().FindOneByOrderNoForUpdate(l.ctx, req.OrderNo)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("order not found")
		}
		orderInfo = current
		closed, err := txStore.Order().ClosePendingOrder(l.ctx, req.OrderNo)
		if err != nil {
			l.Logger.Debugw("close order status update failed",
				zap.String("order_no", req.OrderNo),
				logging.Err(err),
			)
			return err
		}
		if !closed {
			return nil
		}
		if current.CouponReserved && current.Coupon != "" {
			if err := txStore.Coupon().ReleaseUsage(l.ctx, current.Coupon); err != nil {
				return err
			}
		}
		if orderInfo.UserId == 0 {
			orderInfo.GiftAmount = 0
		}
		// refund deduction amount to the wallet gift balance
		if orderInfo.GiftAmount > 0 {
			walletInfo, err := txStore.Wallet().FindOneForUpdate(l.ctx, orderInfo.UserId)
			if err != nil {
				l.Logger.Debugw("close order wallet lookup failed",
					zap.Int64("user_id", orderInfo.UserId),
					logging.Err(err),
				)
				return err
			}
			deduction := walletInfo.GiftAmount + orderInfo.GiftAmount
			walletInfo.GiftAmount = deduction
			err = txStore.Wallet().UpdateBalanceFields(l.ctx, walletInfo)
			if err != nil {
				l.Logger.Debugw("close order gift refund failed",
					zap.Int64("user_id", orderInfo.UserId),
					zap.Int64("gift_amount", orderInfo.GiftAmount),
					logging.Err(err),
				)
				return err
			}
			// Record the deduction refund log

			giftLog := log.Gift{
				Type:        log.GiftTypeIncrease,
				OrderNo:     orderInfo.OrderNo,
				SubscribeId: 0,
				Amount:      orderInfo.GiftAmount,
				Balance:     deduction,
				Remark:      "Order cancellation refund",
				Timestamp:   time.Now().UnixMilli(),
			}
			content, _ := giftLog.Marshal()

			err = txStore.Log().Insert(l.ctx, &log.SystemLog{
				Id:       0,
				Type:     log.TypeGift.Uint8(),
				Date:     time.Now().Format(time.DateOnly),
				ObjectID: walletInfo.UserId,
				Content:  string(content),
			})
			if err != nil {
				l.Logger.Debugw("close order refund log insert failed",
					zap.Int64("user_id", orderInfo.UserId),
					zap.Int64("gift_amount", orderInfo.GiftAmount),
					logging.Err(err),
				)
				return err
			}
		}
		// Restore subscribe inventory if subscribe exists
		if reservesPlanInventory(orderInfo) {
			return txStore.Subscribe().RestoreInventory(l.ctx, orderInfo.SubscribeId)
		}

		return nil
	})
	if err != nil {
		l.Logger.Debugw("close order transaction rolled back",
			zap.String("order_no", req.OrderNo),
			logging.Err(err),
		)
		return err
	}
	return nil
}

// confirmationPayment Determine whether the payment is successful
//
//nolint:unused
func (l *CloseOrderLogic) confirmationPayment(order *order.Order) bool {
	paymentConfig, err := l.svcCtx.Store.Payment().FindOne(l.ctx, order.PaymentId)
	if err != nil {
		l.Logger.Debugw("close order payment config lookup failed",
			zap.String("payment_method", order.Method),
			logging.Err(err),
		)
		return false
	}
	if paymentConfig == nil {
		l.Logger.Warnw("close order payment config missing",
			zap.String("payment_method", order.Method),
		)
		return false
	}
	switch order.Method {
	case AlipayF2f:
		if l.queryAlipay(paymentConfig, order.TradeNo) {
			return true
		}
	case AlipayPlus:
		if l.queryAlipayPlus(paymentConfig, order.TradeNo) {
			return true
		}
	case StripeAlipay:
		if l.queryStripe(paymentConfig, order.TradeNo) {
			return true
		}
	case StripeWeChatPay:
		if l.queryStripe(paymentConfig, order.TradeNo) {
			return true
		}
	default:
		l.Logger.Debugw("close order payment method unsupported",
			zap.String("payment_method", order.Method),
		)
	}
	return false
}

// queryAlipay Query Alipay payment status
//
//nolint:unused
func (l *CloseOrderLogic) queryAlipay(paymentConfig *payment.Payment, tradeNo string) bool {
	config := payment.AlipayF2FConfig{}
	if err := json.Unmarshal([]byte(paymentConfig.Config), &config); err != nil {
		l.Logger.Debugw("close order alipay config unmarshal failed", logging.Err(err))
		return false
	}
	client := alipay.NewClient(alipay.Config{
		AppId:       config.AppId,
		PrivateKey:  config.PrivateKey,
		PublicKey:   config.PublicKey,
		InvoiceName: config.InvoiceName,
		Sandbox:     config.Sandbox,
	})
	status, err := client.QueryTrade(l.ctx, tradeNo)
	if err != nil {
		l.Logger.Warnw("close order alipay trade query failed",
			zap.String("trade_no", tradeNo),
			logging.Err(err),
		)
		return false
	}
	if status == alipay.Success || status == alipay.Finished {
		return true
	}
	return false
}

// queryAlipayPlus Query AlipayPlus payment status
//
//nolint:unused
func (l *CloseOrderLogic) queryAlipayPlus(paymentConfig *payment.Payment, tradeNo string) bool {
	config := payment.AlipayPlusConfig{}
	if err := json.Unmarshal([]byte(paymentConfig.Config), &config); err != nil {
		l.Logger.Debugw("close order alipayplus config unmarshal failed", logging.Err(err))
		return false
	}
	client := alipayplus.NewClient(alipayplus.Config{
		ClientId:        config.ClientId,
		MerchantId:      config.MerchantId,
		PrivateKey:      config.PrivateKey,
		AlipayPublicKey: config.AlipayPublicKey,
		GatewayUrl:      config.GatewayUrl,
		Currency:        paymentConfig.CurrencyUnit,
		PaymentMethod:   config.PaymentMethod,
	})
	status, err := client.QueryTrade(l.ctx, tradeNo)
	if err != nil {
		l.Logger.Warnw("close order alipayplus trade query failed",
			zap.String("trade_no", tradeNo),
			logging.Err(err),
		)
		return false
	}
	if status == alipayplus.Success {
		return true
	}
	return false
}

// queryStripe Query Stripe payment status
//
//nolint:unused
func (l *CloseOrderLogic) queryStripe(paymentConfig *payment.Payment, tradeNo string) bool {
	config := payment.StripeConfig{}
	if err := json.Unmarshal([]byte(paymentConfig.Config), &config); err != nil {
		l.Logger.Debugw("close order stripe config unmarshal failed", logging.Err(err))
		return false
	}
	client := stripe.NewClient(stripe.Config{
		PublicKey:     config.PublicKey,
		SecretKey:     config.SecretKey,
		WebhookSecret: config.WebhookSecret,
	})
	status, err := client.QueryOrderStatus(tradeNo)
	if err != nil {
		l.Logger.Warnw("close order stripe status query failed",
			zap.String("trade_no", tradeNo),
			logging.Err(err),
		)
		return false
	}
	return status
}
