package system

import (
	"context"
	"slices"
	"strconv"

	"github.com/perfect-panel/server/initialize"
	"github.com/perfect-panel/server/internal/config"
	"github.com/perfect-panel/server/internal/logic/nodeconfig"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"

	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
)

type UpdateNodeConfigLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateNodeConfigLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateNodeConfigLogic {
	return &UpdateNodeConfigLogic{
		Logger: zap.S(),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UpdateNodeConfigLogic) UpdateNodeConfig(req *types.NodeConfig) error {
	fields := convertedConfigFields(*req)
	fields = slices.DeleteFunc(fields, func(field configFieldValue) bool {
		return field.key == nodeconfig.SSEHeartbeatIntervalKey
	})
	if req.SSEHeartbeatInterval != nil {
		fields = append(fields, configFieldValue{
			key:   nodeconfig.SSEHeartbeatIntervalKey,
			value: strconv.FormatInt(*req.SSEHeartbeatInterval, 10),
			typ:   "int64",
		})
	}
	err := updateConfigFields(l.ctx, l.svcCtx, "server", fields, config.NodeConfigKey)
	if err != nil {
		l.Logger.Debugw("update node config error", zap.Any("err", err.Error()))
		return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseUpdateError), "update server config error: %v", err)
	}
	initialize.Node(l.svcCtx)
	return nil
}
