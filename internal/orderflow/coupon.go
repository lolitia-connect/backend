package orderflow

import (
	"context"
	"time"

	"github.com/perfect-panel/server/internal/model/coupon"
	"github.com/perfect-panel/server/internal/model/order"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/xerr"
)

func CheckCouponRegistration(c *coupon.Coupon, registeredAt time.Time) error {
	if !c.AllowsRegistration(registeredAt) {
		return xerr.NewErrCodeMsg(xerr.CouponNotApplicable, "coupon requires an account registered by the cutoff")
	}
	return nil
}

func ReserveCoupon(ctx context.Context, store repository.Store, current *order.Order, owner *user.User) error {
	if current.Coupon == "" {
		return nil
	}
	couponInfo, err := store.Coupon().FindOneByCode(ctx, current.Coupon)
	if err != nil {
		return err
	}
	if !couponInfo.ReservableAt(time.Now()) {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "coupon is unavailable")
	}
	var registeredAt time.Time
	if current.UserId > 0 && owner != nil && owner.Id == current.UserId {
		registeredAt = owner.CreatedAt
	}
	if err := CheckCouponRegistration(couponInfo, registeredAt); err != nil {
		return err
	}
	plans := tool.StringToInt64Slice(couponInfo.Subscribe)
	if len(plans) > 0 && !tool.Contains(plans, current.SubscribeId) {
		return xerr.NewErrCode(xerr.CouponNotApplicable)
	}
	if err := store.Coupon().ReserveUsage(ctx, current.Coupon, registeredAt); err != nil {
		return err
	}
	if couponInfo.UserLimit > 0 {
		var count int64
		if current.UserId > 0 {
			count, err = store.Order().CountUserCouponUsage(ctx, current.UserId, current.Coupon)
		} else if current.GuestAuthType != "" && current.GuestIdentifier != "" {
			count, err = store.Order().CountGuestCouponUsage(ctx, current.GuestAuthType, current.GuestIdentifier, current.Coupon)
		} else {
			return xerr.NewErrCodeMsg(xerr.CouponInsufficientUsage, "guest coupon usage cannot be verified")
		}
		if err != nil {
			return err
		}
		if count >= couponInfo.UserLimit {
			return xerr.NewErrCode(xerr.CouponInsufficientUsage)
		}
	}
	current.CouponReserved = true
	return nil
}
