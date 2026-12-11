package emailLogic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"text/template"
	"time"

	"go.uber.org/zap"

	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/model/log"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/email"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/queue/types"
)

type SendEmailLogic struct {
	svcCtx *svc.ServiceContext
}

func NewSendEmailLogic(svcCtx *svc.ServiceContext) *SendEmailLogic {
	return &SendEmailLogic{
		svcCtx: svcCtx,
	}
}

func renderEmailTemplate(name, text string, data map[string]interface{}) (string, error) {
	tpl, err := template.New(name).Parse(text)
	if err != nil {
		return "", err
	}
	var result bytes.Buffer
	if err := tpl.Execute(&result, data); err != nil {
		return "", err
	}
	return result.String(), nil
}

// resolveSubject prefers the operator-configured subject over the fallback
// literal the producer queued. The configured subject renders with the same
// data as the body; if it fails to render it is still sent as raw text,
// because a localized subject with a template typo beats silently reverting
// to English.
func resolveSubject(configured, fallback string, data map[string]interface{}) string {
	if configured == "" {
		return fallback
	}
	rendered, err := renderEmailTemplate("subject", configured, data)
	if err != nil {
		logging.Sugar(logging.ModuleEmail).Warnw("email subject template render failed, sending raw text", logging.Err(err))
		return configured
	}
	return rendered
}
func (l *SendEmailLogic) ProcessTask(ctx context.Context, task *asynq.Task) error {
	logger := logging.Sugar(logging.ModuleEmail)
	var payload types.SendEmailPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		logger.Warnw("email payload invalid", logging.Err(err))
		return fmt.Errorf("invalid email payload: %w", asynq.SkipRetry)
	}
	if payload.Type == types.EmailTypeVerify {
		if err := normalizeVerificationType(payload.Content); err != nil {
			return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
		}
	}
	messageLog := log.Message{
		Metadata: payload.Metadata,
		Platform: l.svcCtx.Config.Email.Platform,
		To:       payload.Email,
		Subject:  payload.Subject,
		Content:  payload.Content,
	}
	sender, err := email.NewSender(l.svcCtx.Config.Email.Platform, l.svcCtx.Config.Email.PlatformConfig, l.svcCtx.Config.Site.SiteName)
	if err != nil {
		// A misconfigured relay cannot be fixed by retrying the task.
		logger.Warnw("email sender unavailable", zap.String("platform", l.svcCtx.Config.Email.Platform), logging.Err(err))
		return fmt.Errorf("create email sender: %w", asynq.SkipRetry)
	}
	// The operator-configured subject of a typed notification wins over the
	// literal queued by the producer; it renders with the same data as the
	// body so subjects can interpolate {{.SiteName}} and friends.
	var content, bodyTemplate, subjectTemplate string
	switch payload.Type {
	case types.EmailTypeVerify:
		bodyTemplate = l.svcCtx.Config.Email.VerifyEmailTemplate
		subjectTemplate = l.svcCtx.Config.Email.VerifyEmailSubject
	case types.EmailTypeMaintenance:
		bodyTemplate = l.svcCtx.Config.Email.MaintenanceEmailTemplate
		subjectTemplate = l.svcCtx.Config.Email.MaintenanceEmailSubject
	case types.EmailTypeExpiration:
		bodyTemplate = l.svcCtx.Config.Email.ExpirationEmailTemplate
		subjectTemplate = l.svcCtx.Config.Email.ExpirationEmailSubject
	case types.EmailTypeTrafficExceed:
		bodyTemplate = l.svcCtx.Config.Email.TrafficExceedEmailTemplate
		subjectTemplate = l.svcCtx.Config.Email.TrafficExceedEmailSubject
	case types.EmailTypeCustom:
		if payload.Content == nil {
			return fmt.Errorf("custom email content is empty: %w", asynq.SkipRetry)
		}
		if tpl, ok := payload.Content["content"].(string); !ok {
			return fmt.Errorf("custom email content is not a string: %w", asynq.SkipRetry)
		} else {
			content = tpl
		}
	default:
		return fmt.Errorf("unsupported email type %q: %w", payload.Type, asynq.SkipRetry)
	}
	if bodyTemplate != "" {
		rendered, renderErr := renderEmailTemplate(payload.Type, bodyTemplate, payload.Content)
		if renderErr != nil {
			return fmt.Errorf("render email template: %w: %v", asynq.SkipRetry, renderErr)
		}
		content = rendered
	}
	subject := resolveSubject(subjectTemplate, payload.Subject, payload.Content)
	messageLog.Subject = subject

	if err := email.SendContext(ctx, sender, []string{payload.Email}, subject, content); err != nil {
		// Transient relay problems are worth a retry; the queue records the
		// failure once it is final.
		logger.Debugw("email delivery failed", zap.String("platform", messageLog.Platform), logging.Err(err))
		return err
	}
	messageLog.Status = 1
	emailLog, err := messageLog.Marshal()
	if err != nil {
		logger.Warnw("email message log marshal failed", logging.Err(err))
		return nil
	}

	if err = l.svcCtx.Store.Log().Insert(ctx, &log.SystemLog{
		Type:     log.TypeEmailMessage.Uint8(),
		Date:     time.Now().Format("2006-01-02"),
		ObjectID: 0,
		Content:  string(emailLog),
	}); err != nil {
		logger.Warnw("email message log insert failed", logging.Err(err))
		return nil
	}
	return nil
}

func normalizeVerificationType(content map[string]interface{}) error {
	value, ok := content["Type"].(float64)
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) || (value != 1 && value != 2) {
		return fmt.Errorf("invalid verification email purpose")
	}
	content["Type"] = uint8(value)
	return nil
}
