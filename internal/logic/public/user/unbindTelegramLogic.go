package user

import (
	"context"
	"strconv"
	"time"

	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/logging"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/perfect-panel/server/internal/logic/telegram"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type UnbindTelegramLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Unbind Telegram
func NewUnbindTelegramLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UnbindTelegramLogic {
	return &UnbindTelegramLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UnbindTelegramLogic) UnbindTelegram() error {
	// Get User Info
	u, ok := l.ctx.Value(constant.CtxKeyUser).(*user.User)

	if !ok {
		zap.S().Debugw("request rejected", zap.String("reason", "request has no authenticated user"))
		return errors.Wrapf(xerr.NewErrCode(xerr.InvalidAccess), "Invalid Access")
	}
	method, err := l.svcCtx.Store.User().FindUserAuthMethodByPlatform(l.ctx, u.Id, "telegram")
	if err != nil {
		l.Logger.Debugw("telegram auth method lookup failed", zap.Int64("user_id", u.Id), logging.Err(err))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "Find User Auth Method By Platform Failed")
	}

	userTelegramChatId, err := strconv.ParseInt(method.AuthIdentifier, 10, 64)
	if err != nil {
		l.Logger.Debugw("telegram identifier invalid", zap.Int64("user_id", u.Id), logging.Err(err))
		return errors.Wrapf(xerr.NewErrCode(xerr.ERROR), "ParseInt Error")
	}

	if userTelegramChatId == 0 {
		return errors.Wrapf(xerr.NewErrCode(xerr.TelegramNotBound), "Unbind Telegram")
	}

	// Unbind Telegram
	err = l.svcCtx.Store.User().DeleteUserAuthMethods(l.ctx, u.Id, "telegram")
	if err != nil {
		l.Logger.Debugw("telegram auth method delete failed", zap.Int64("user_id", u.Id), logging.Err(err))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseDeletedError), "Delete User Auth Methods Failed")
	}
	// Unbind Telegram Success send message with chatId
	text, err := telegram.RenderMarkdownV2(telegram.UnbindNotify, map[string]string{
		"Id":   strconv.FormatInt(u.Id, 10),
		"Time": time.Now().Format("2006-01-02 15:04:05"),
	})
	if err != nil {
		l.Logger.Debugw("telegram message render failed", zap.Int64("user_id", u.Id), logging.Err(err))
		return nil
	}
	if l.svcCtx.TelegramBot == nil {
		l.Logger.Debug("telegram notify skipped, bot not configured")
		return nil
	}
	_, err = l.svcCtx.TelegramBot.SendMessage(l.ctx, &tgbot.SendMessageParams{
		ChatID:    userTelegramChatId,
		Text:      text,
		ParseMode: models.ParseModeMarkdown,
	})
	if err != nil {
		l.Logger.Warnw("telegram notify failed", zap.Int64("user_id", u.Id), logging.Err(err))
		return nil
	}
	return nil
}
