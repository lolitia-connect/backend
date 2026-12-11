package middleware

import (
	"context"
	"fmt"
	"strings"

	"github.com/perfect-panel/server/internal/config"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/usersession"
	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/hertzx"
	"github.com/perfect-panel/server/pkg/jwt"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/requestmeta"
	"github.com/perfect-panel/server/pkg/result"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

func AuthMiddleware(svc *svc.ServiceContext) func(c *hertzx.Context) {
	return func(c *hertzx.Context) {
		ctx, err := AuthenticateRequest(c.Request.Context(), svc, c.GetHeader("Authorization"), c.Request.URL.Path)
		if err != nil {
			result.HttpResult(c, nil, err)
			c.Abort()
			return
		}
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// OptionalAuthMiddleware attaches the authenticated user when the request
// carries a valid session and otherwise lets the request through anonymously.
// The V2 order routes serve both signed-in owners and guests who hold a
// checkout capability, so they cannot require a session the way AuthMiddleware
// does. An invalid or expired token is treated as anonymous rather than as an
// error: the capability check that follows is what actually authorizes the
// request.
func OptionalAuthMiddleware(svc *svc.ServiceContext) func(c *hertzx.Context) {
	return func(c *hertzx.Context) {
		token := c.GetHeader("Authorization")
		if token != "" {
			if ctx, err := AuthenticateRequest(c.Request.Context(), svc, token, c.Request.URL.Path); err == nil {
				c.Request = c.Request.WithContext(ctx)
			}
		}
		c.Next()
	}
}

func AuthenticateRequest(ctx context.Context, svc *svc.ServiceContext, token string, path string) (context.Context, error) {
	jwtConfig := svc.Config.JwtAuth
	if token == "" {
		zap.S().Debugw("request rejected", zap.String("reason", "token is empty"))
		return ctx, errors.Wrapf(xerr.NewErrCode(xerr.ErrorTokenEmpty), "Token Empty")
	}

	claims, err := jwt.ParseJwtToken(token, jwtConfig.AccessSecret)
	if err != nil {
		zap.S().Debugw("jwt parse failed", logging.Err(err))
		return ctx, errors.Wrapf(xerr.NewErrCode(xerr.ErrorTokenExpire), "Token Invalid")
	}

	userId, sessionId, loginType, err := jwt.SessionClaims(claims)
	if err != nil {
		return ctx, xerr.NewErrCode(xerr.InvalidAccess)
	}
	sessionIdCacheKey := fmt.Sprintf("%v:%v", config.SessionIdKey, sessionId)
	value, err := svc.Redis.Get(ctx, sessionIdCacheKey).Result()
	if err != nil {
		zap.S().Debugw("session lookup failed", zap.Int64("user_id", userId), logging.Err(err))
		return ctx, errors.Wrapf(xerr.NewErrCode(xerr.InvalidAccess), "Invalid Access")
	}

	if value != fmt.Sprintf("%v", userId) {
		zap.S().Debugw("session user mismatch", zap.Int64("user_id", userId))
		return ctx, errors.Wrapf(xerr.NewErrCode(xerr.InvalidAccess), "Invalid Access")
	}
	if err := usersession.Check(ctx, svc.Redis, userId, claims); err != nil {
		return ctx, xerr.NewErrCode(xerr.InvalidAccess)
	}

	userInfo, err := svc.Store.User().FindOne(ctx, userId)
	if err != nil {
		zap.S().Debugw("user lookup failed", zap.Int64("user_id", userId), logging.Err(err))
		return ctx, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "Database Query Error")
	}

	// Check if user is enabled
	if userInfo == nil || userInfo.DeletedAt != nil || userInfo.Enable == nil || !*userInfo.Enable {
		return ctx, errors.Wrapf(xerr.NewErrCode(xerr.UserDisabled), "User Disabled")
	}

	paths := strings.Split(path, "/")
	if tool.StringSliceContains(paths, "admin") && (userInfo.IsAdmin == nil || !*userInfo.IsAdmin) {
		zap.S().Debugw("admin access denied", zap.Int64("user_id", userId))
		return ctx, errors.Wrapf(xerr.NewErrCode(xerr.InvalidAccess), "Invalid Access")
	}

	ctx = context.WithValue(ctx, constant.CtxLoginType, loginType)
	ctx = context.WithValue(ctx, constant.CtxKeyUser, userInfo)
	ctx = context.WithValue(ctx, constant.CtxKeySessionID, sessionId)
	return requestmeta.WithActor(ctx, userId), nil
}
