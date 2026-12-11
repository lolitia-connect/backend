package initialize

import (
	"context"
	"fmt"

	"github.com/perfect-panel/server/internal/config"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/tool"
	"go.uber.org/zap"
)

func Currency(ctx *svc.ServiceContext) {
	// Retrieve system currency configuration
	currency, err := ctx.Store.System().GetCurrencyConfig(context.Background())
	if err != nil {
		zap.S().Errorw("currency configuration lookup failed", logging.Err(err))
		panic(fmt.Errorf("get currency configuration: %w", err))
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
	zap.S().Infow("currency configuration loaded",
		zap.String("unit", ctx.Config.Currency.Unit),
		zap.String("symbol", ctx.Config.Currency.Symbol),
	)
}
