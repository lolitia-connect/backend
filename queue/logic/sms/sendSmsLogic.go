package smslogic

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/model/log"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/sms"
	"github.com/perfect-panel/server/queue/types"
)

type SmsSendCount struct {
	Count    int   `json:"count"`
	CreateAt int64 `json:"create_at"`
}

type SendSmsLogic struct {
	svcCtx *svc.ServiceContext
}

func NewSendSmsLogic(svcCtx *svc.ServiceContext) *SendSmsLogic {
	return &SendSmsLogic{
		svcCtx: svcCtx,
	}
}
func (l *SendSmsLogic) ProcessTask(ctx context.Context, task *asynq.Task) error {
	logger := logging.Sugar(logging.ModuleSMS)
	var payload types.SendSmsPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		logger.Warnw("sms payload invalid", logging.Err(err))
		return fmt.Errorf("invalid sms payload: %w", asynq.SkipRetry)
	}
	client, err := sms.NewSender(l.svcCtx.Config.Mobile.Platform, l.svcCtx.Config.Mobile.PlatformConfig)
	if err != nil {
		// A misconfigured platform cannot be fixed by retrying.
		logger.Warnw("sms sender unavailable",
			zap.String("platform", l.svcCtx.Config.Mobile.Platform),
			logging.Err(err),
		)
		return fmt.Errorf("create sms sender: %w", asynq.SkipRetry)
	}
	createSms := &log.Message{
		Metadata: payload.Metadata,
		Platform: l.svcCtx.Config.Mobile.Platform,
		To:       fmt.Sprintf("+%s%s", payload.TelephoneArea, payload.Telephone),
		Subject:  constant.ParseVerifyType(payload.Type).String(),
		Content: map[string]interface{}{
			"content": client.GetSendCodeContent(payload.Content),
		},
	}
	err = client.SendCode(payload.TelephoneArea, payload.Telephone, payload.Content)

	if err != nil {
		if l.svcCtx.Config.Model == constant.DevMode {
			logger.Warnw("sms delivery failed in dev mode, ignoring", logging.Err(err))
			return nil
		}
		logger.Debugw("sms delivery failed", zap.Uint8("type", payload.Type), logging.Err(err))
		createSms.Status = 2
	} else {
		createSms.Status = 1
		logger.Debugw("sms delivered", zap.Uint8("type", payload.Type))
	}

	content, _ := createSms.Marshal()
	if err := l.svcCtx.Store.Log().Insert(ctx, &log.SystemLog{
		Type:     log.TypeMobileMessage.Uint8(),
		Date:     time.Now().Format("2006-01-02"),
		ObjectID: 0,
		Content:  string(content),
	}); err != nil {
		logger.Warnw("sms message log insert failed", logging.Err(err))
	}
	return nil
}
