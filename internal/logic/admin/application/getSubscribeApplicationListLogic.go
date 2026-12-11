package application

import (
	"context"
	"encoding/json"

	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type GetSubscribeApplicationListLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewGetSubscribeApplicationListLogic Get subscribe application list
func NewGetSubscribeApplicationListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetSubscribeApplicationListLogic {
	return &GetSubscribeApplicationListLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetSubscribeApplicationListLogic) GetSubscribeApplicationList(req *types.GetSubscribeApplicationListRequest) (resp *types.GetSubscribeApplicationListResponse, err error) {
	data, err := l.svcCtx.Store.Client().List(l.ctx)
	if err != nil {
		l.Logger.Debugw("subscribe application list query failed", logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "Failed to get subscribe application list")
	}
	var list []types.SubscribeApplication
	for _, item := range data {
		var temp types.DownloadLink
		if item.DownloadLink != "" {
			_ = json.Unmarshal([]byte(item.DownloadLink), &temp)
		}
		list = append(list, types.SubscribeApplication{
			Id:                item.Id,
			Name:              item.Name,
			Description:       item.Description,
			Icon:              item.Icon,
			Scheme:            item.Scheme,
			UserAgent:         item.UserAgent,
			IsDefault:         item.IsDefault,
			SubscribeTemplate: item.SubscribeTemplate,
			OutputFormat:      item.OutputFormat,
			DefaultParams:     item.DefaultParams,
			RuleSetIds:        item.RuleSetIds,
			ProxyGroupIds:     item.ProxyGroupIds,
			RouteIds:          item.RouteIds,
			DownloadLink:      temp,
			CreatedAt:         item.CreatedAt.UnixMilli(),
			UpdatedAt:         item.UpdatedAt.UnixMilli(),
		})
	}
	resp = &types.GetSubscribeApplicationListResponse{
		Total: int64(len(list)),
		List:  list,
	}
	return
}
