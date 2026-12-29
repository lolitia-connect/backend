package server

import (
	"context"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
)

type GetServerDetailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetServerDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetServerDetailLogic {
	return &GetServerDetailLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *GetServerDetailLogic) GetServerDetail(req *types.GetServerDetailRequest) (*types.Server, error) {
	data, err := l.svcCtx.Store.Node().FindOneServer(l.ctx, req.Id)
	if ent.IsNotFound(err) {
		return nil, xerr.NewErrCode(xerr.NodeNotExist)
	}
	if err != nil {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "find server: %v", err)
	}
	protocols, err := data.UnmarshalProtocols()
	if err != nil {
		return nil, errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "decode server protocols: %v", err)
	}
	// The read-only detail page doesn't need the list editor's credentials.
	for i := range protocols {
		p := &protocols[i]
		p.CertDNSEnv = ""
		p.RealityPrivateKey = ""
		p.ServerKey = ""
		p.ObfsPassword = ""
		p.EncryptionPrivateKey = ""
		p.EncryptionPassword = ""
		p.ProtocolParam = ""
		p.ObfsParam = ""
	}
	return serverResponse(l.ctx, l.svcCtx, data, protocols)
}
