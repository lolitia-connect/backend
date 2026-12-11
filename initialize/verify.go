package initialize

import (
	"context"

	"go.uber.org/zap"

	"github.com/perfect-panel/server/internal/config"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/tool"
)

type verifyConfig struct {
	TurnstileSiteKey          string
	TurnstileSecret           string
	EnableLoginVerify         bool
	EnableRegisterVerify      bool
	EnableResetPasswordVerify bool
}

func Verify(svc *svc.ServiceContext) {
	zap.S().Debug("verify config initialization")
	configs, err := svc.Store.System().GetVerifyConfig(context.Background())
	if err != nil {
		zap.S().Errorw("get Verify Config Error", zap.Any("err", err.Error()))
		return
	}
	var verify verifyConfig
	tool.SystemConfigSliceReflectToStruct(configs, &verify)
	svc.Config.Verify = config.Verify{
		TurnstileSiteKey:    verify.TurnstileSiteKey,
		TurnstileSecret:     verify.TurnstileSecret,
		LoginVerify:         verify.EnableLoginVerify,
		RegisterVerify:      verify.EnableRegisterVerify,
		ResetPasswordVerify: verify.EnableResetPasswordVerify,
	}

	zap.S().Debug("verify code config initialization")

	var verifyCodeConfig config.VerifyCode
	cfg, err := svc.Store.System().GetVerifyCodeConfig(context.Background())
	if err != nil {
		zap.S().Errorw("get Verify Code Config Error", zap.String("err", err.Error()))
		return
	}
	tool.SystemConfigSliceReflectToStruct(cfg, &verifyCodeConfig)
	svc.Config.VerifyCode = verifyCodeConfig
}
