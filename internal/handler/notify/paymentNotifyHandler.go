package notify

import (
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/perfect-panel/server/internal/logic/notify"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/hertzx"
	"github.com/perfect-panel/server/pkg/payment"
	"github.com/perfect-panel/server/pkg/result"
	"go.uber.org/zap"
)

// PaymentNotifyHandler Payment Notify
func PaymentNotifyHandler(svcCtx *svc.ServiceContext) func(c *hertzx.Context) {
	return func(c *hertzx.Context) {
		platform, ok := c.Request.Context().Value(constant.CtxKeyPlatform).(string)
		if !ok {
			zap.S().Infow("payment notification rejected", zap.String("reason", "platform not found"))
			result.HttpResult(c, nil, fmt.Errorf("platform not found"))
			return
		}

		switch payment.ParsePlatform(platform) {
		case payment.EPay, payment.CryptoSaaS:
			req := &types.EPayNotifyRequest{}
			if err := c.ShouldBind(req); err != nil {
				result.HttpResult(c, nil, err)
				return
			}
			if err := c.Request.ParseForm(); err != nil {
				zap.L().Debug("invalid notification form")
				c.String(http.StatusBadRequest, "%s", "invalid payment notification")
				return
			}
			l := notify.NewEPayNotifyLogic(c.Request.Context(), svcCtx, notify.EPayNotifyMeta{
				Method: c.Request.Method,
				Params: formValues(c.Request.Form),
				Values: c.Request.Form,
			})
			if err := l.EPayNotify(req); err != nil {
				if !notify.IsRejectedNotification(err) {
					zap.L().Error("epay notification failed", zap.Error(err))
				}
				c.String(http.StatusBadRequest, "%s", err.Error())
				return
			}
			c.String(http.StatusOK, "%s", "success")
		case payment.Stripe:
			l := notify.NewStripeNotifyLogic(c.Request.Context(), svcCtx)
			if err := l.StripeNotify(c.Request, c.Writer); err != nil {
				if notify.IsRejectedNotification(err) {
					c.String(http.StatusBadRequest, "%s", "invalid payment notification")
					return
				}
				c.String(http.StatusInternalServerError, "%s", "payment notification could not be processed")
				return
			}
			result.HttpResult(c, nil, nil)

		case payment.Cryptomus:
			// Cryptomus posts a JSON webhook whose signature covers the raw
			// body, so the untouched bytes must reach the verifier.
			l := notify.NewCryptomusNotifyLogic(c.Request.Context(), svcCtx)
			if err := l.CryptomusNotify(hertzx.RequestContext(c).Request.Body()); err != nil {
				if !notify.IsRejectedNotification(err) {
					zap.L().Error("cryptomus notification failed", zap.Error(err))
				}
				c.String(http.StatusBadRequest, "%s", err.Error())
				return
			}
			c.String(http.StatusOK, "%s", "OK")

		case payment.AlipayF2F:
			l := notify.NewAlipayNotifyLogic(c.Request.Context(), svcCtx)
			if err := l.AlipayNotify(c.Request); err != nil {
				result.HttpResult(c, nil, err)
				return
			}
			// Return success to alipay
			c.String(http.StatusOK, "%s", "success")

		case payment.AlipayPlus:
			l := notify.NewAlipayPlusNotifyLogic(c.Request.Context(), svcCtx)
			if err := l.AlipayPlusNotify(c.Request); err != nil {
				result.HttpResult(c, nil, err)
				return
			}
			c.Header("response-time", time.Now().Format(time.RFC3339))
			if clientID := c.GetHeader("Client-Id"); clientID != "" {
				c.Header("client-id", clientID)
			}
			c.JSON(http.StatusOK, hertzx.H{
				"result": hertzx.H{
					"resultCode":    "SUCCESS",
					"resultStatus":  "S",
					"resultMessage": "Success",
				},
			})

		default:
			zap.S().Infow("payment notification rejected",
				zap.String("platform", platform),
				zap.String("reason", "unsupported platform"),
			)
		}
	}
}

func formValues(values url.Values) map[string]string {
	params := make(map[string]string)
	for key, value := range values {
		if len(value) > 0 {
			params[key] = value[0]
		}
	}
	return params
}
