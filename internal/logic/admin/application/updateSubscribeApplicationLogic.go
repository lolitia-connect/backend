package application

import (
	"context"

	"github.com/perfect-panel/server/internal/model/client"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/tool"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type UpdateSubscribeApplicationLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewUpdateSubscribeApplicationLogic Update subscribe application
func NewUpdateSubscribeApplicationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateSubscribeApplicationLogic {
	return &UpdateSubscribeApplicationLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UpdateSubscribeApplicationLogic) UpdateSubscribeApplication(req *types.UpdateSubscribeApplicationRequest) (resp *types.SubscribeApplication, err error) {
	data, err := l.svcCtx.Store.Client().FindOne(l.ctx, req.Id)
	if err != nil {
		l.Logger.Debugw("subscribe application lookup failed", zap.Int64("application_id", req.Id), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "Failed to find subscribe application with ID %d", req.Id)
	}
	var link client.DownloadLink
	tool.DeepCopy(&link, req.DownloadLink)
	linkData, err := link.Marshal()
	if err != nil {
		l.Logger.Debugw("subscribe application download link marshal failed", logging.Err(err))
		return nil, errors.Wrap(xerr.NewErrCode(xerr.ERROR), " Failed to marshal download link")
	}

	data.Name = req.Name
	data.Icon = req.Icon
	data.Description = req.Description
	data.Scheme = req.Scheme
	data.UserAgent = req.UserAgent
	data.IsDefault = req.IsDefault
	data.SubscribeTemplate = req.SubscribeTemplate
	data.OutputFormat = req.OutputFormat
	data.DefaultParams = req.DefaultParams
	data.RuleSetIds = req.RuleSetIds
	data.ProxyGroupIds = req.ProxyGroupIds
	data.RouteIds = req.RouteIds
	data.DownloadLink = string(linkData)
	err = l.svcCtx.Store.Client().Update(l.ctx, data)
	if err != nil {
		l.Logger.Debugw("subscribe application update failed", zap.Int64("application_id", req.Id), logging.Err(err))
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseUpdateError), "Failed to update subscribe application with ID %d", req.Id)
	}
	resp = &types.SubscribeApplication{}
	tool.DeepCopy(&resp, data)
	resp.DownloadLink = req.DownloadLink
	return
}
