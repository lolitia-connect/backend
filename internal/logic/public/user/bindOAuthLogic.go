package user

import (
	"context"
	"fmt"
	"net/url"

	"github.com/perfect-panel/server/internal/model/auth"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/pkg/constant"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/oauth/facebook"
	"github.com/perfect-panel/server/pkg/oauth/github"
	"github.com/perfect-panel/server/pkg/oauth/google"
	"github.com/perfect-panel/server/pkg/oauth/telegram"
	"github.com/perfect-panel/server/pkg/oauthstate"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"golang.org/x/oauth2"

	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"go.uber.org/zap"
)

type BindOAuthLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Bind OAuth
func NewBindOAuthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BindOAuthLogic {
	return &BindOAuthLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BindOAuthLogic) BindOAuth(req *types.BindOAuthRequest) (resp *types.BindOAuthResponse, err error) {
	if req.Method == "apple" || req.Method == "telegram" {
		if err := oauthstate.ValidateRedirect(req.Redirect, l.svcCtx.Config.Site.Host); err != nil {
			return nil, err
		}
	}
	var uri string
	switch req.Method {
	case "google":
		uri, err = l.google(req)
	case "apple":
		uri, err = l.apple(req)
	case "telegram":
		uri, err = l.telegram(req)
	case "github":
		uri, err = l.github(req)
	case "facebook":
		uri, err = l.facebook(req)
	default:
		l.Logger.Debugw("oauth bind rejected", zap.String("provider", req.Method), zap.String("reason", "unsupported provider"))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.ERROR), "oauth login method not support: %v", req.Method)
	}
	if err != nil {
		l.Logger.Debugw("oauth bind failed", zap.String("provider", req.Method), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.ERROR), "error bind oauth: %v", err.Error())
	}
	return &types.BindOAuthResponse{
		Redirect: uri,
	}, nil
}

func (l *BindOAuthLogic) google(req *types.BindOAuthRequest) (string, error) {
	authMethod, err := l.svcCtx.Store.Auth().FindOneByMethod(l.ctx, "google")
	if err != nil {
		return "", err
	}
	cfg := new(auth.GoogleAuthConfig)
	err = cfg.Unmarshal(authMethod.Config)
	if err != nil {
		l.Logger.Debugw("oauth config invalid", zap.String("provider", "google"), logging.Err(err))
		return "", err
	}
	client := google.New(&google.Config{
		ClientID:     cfg.ClientId,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  req.Redirect,
	})
	// generate the state code
	code, err := l.issueState("google", req.Redirect)
	if err != nil {
		return "", err
	}
	uri := client.AuthCodeURL(code, oauth2.AccessTypeOffline)
	return uri, nil
}

func (l *BindOAuthLogic) facebook(req *types.BindOAuthRequest) (string, error) {
	authMethod, err := l.svcCtx.Store.Auth().FindOneByMethod(l.ctx, "facebook")
	if err != nil {
		return "", err
	}
	var cfg auth.FacebookAuthConfig
	if err = cfg.Unmarshal(authMethod.Config); err != nil {
		l.Logger.Debugw("oauth config invalid", zap.String("provider", "facebook"), logging.Err(err))
		return "", err
	}
	client := facebook.New(&facebook.Config{
		ClientID:     cfg.ClientId,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  req.Redirect,
	})
	code, err := l.issueState("facebook", req.Redirect)
	if err != nil {
		return "", err
	}
	return client.AuthCodeURL(code, oauth2.AccessTypeOffline), nil
}
func (l *BindOAuthLogic) apple(req *types.BindOAuthRequest) (string, error) {
	authMethod, err := l.svcCtx.Store.Auth().FindOneByMethod(l.ctx, "apple")
	if err != nil {
		return "", err
	}
	var cfg auth.AppleAuthConfig
	err = cfg.Unmarshal(authMethod.Config)
	if err != nil {
		l.Logger.Debugw("oauth config invalid", zap.String("provider", "apple"), logging.Err(err))
		return "", err
	}
	uri := "https://appleid.apple.com/auth/authorize?client_id=%s&redirect_uri=%s&response_type=code&state=%s&scope=name email&response_mode=form_post"
	// generate the state code
	code, err := l.issueState("apple", req.Redirect)
	if err != nil {
		l.Logger.Debugw("oauth state issue failed", zap.String("provider", "apple"), logging.Err(err))
		return "", err
	}
	return fmt.Sprintf(uri, url.QueryEscape(cfg.ClientId), url.QueryEscape(cfg.CallbackURL()), code), nil
}
func (l *BindOAuthLogic) github(req *types.BindOAuthRequest) (string, error) {
	authMethod, err := l.svcCtx.Store.Auth().FindOneByMethod(l.ctx, "github")
	if err != nil {
		return "", err
	}
	var cfg auth.GithubAuthConfig
	if err = cfg.Unmarshal(authMethod.Config); err != nil {
		l.Logger.Debugw("oauth config invalid", zap.String("provider", "github"), logging.Err(err))
		return "", err
	}
	client := github.New(&github.Config{
		ClientID:     cfg.ClientId,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  req.Redirect,
	})
	code, err := l.issueState("github", req.Redirect)
	if err != nil {
		return "", err
	}
	return client.AuthCodeURL(code, oauth2.AccessTypeOffline), nil
}

func (l *BindOAuthLogic) telegram(req *types.BindOAuthRequest) (string, error) {
	authMethod, err := l.svcCtx.Store.Auth().FindOneByMethod(l.ctx, "telegram")
	if err != nil {
		return "", err
	}
	var cfg auth.TelegramAuthConfig
	err = cfg.Unmarshal(authMethod.Config)
	if err != nil {
		l.Logger.Debugw("oauth config invalid", zap.String("provider", "telegram"), logging.Err(err))
		return "", err
	}
	code, err := l.issueState("telegram", req.Redirect)
	if err != nil {
		return "", err
	}
	return telegram.BuildTelegramOAuthURL(cfg.BotToken, code, req.Redirect)
}

func (l *BindOAuthLogic) issueState(provider, redirect string) (string, error) {
	account, ok := l.ctx.Value(constant.CtxKeyUser).(*user.User)
	if !ok || account == nil {
		return "", xerr.NewErrCode(xerr.InvalidAccess)
	}
	return oauthstate.Issue(l.ctx, l.svcCtx.Redis, provider, "bind", account.Id, redirect)
}
