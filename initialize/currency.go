package initialize

import (
	"context"
	"fmt"

	"github.com/perfect-panel/server/internal/config"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/tool"
	"go.uber.org/zap"
)

func Currency(ctx *svc.ServiceContext) {
	// Retrieve system currency configuration
	currency, err := ctx.Store.System().GetCurrencyConfig(context.Background())
	if err != nil {
		zap.S().Errorw("failed to get currency configuration", zap.String("err", err.Error()))
		panic(fmt.Sprintf("[INIT] Failed to get currency configuration: %v", err.Error()))
	}
	// Parse currency configuration
	configs := struct {
		CurrencyUnit   string
		CurrencySymbol string
		AccessKey      string
	}{}
	tool.SystemConfigSliceReflectToStruct(currency, &configs)
	ctx.ClearCNYRates()
	ctx.Config.Currency = config.Currency{
		Unit:      configs.CurrencyUnit,
		Symbol:    configs.CurrencySymbol,
		AccessKey: configs.AccessKey,
	}
	zap.S().Infof("currency configuration: %v", ctx.Config.Currency)
}
