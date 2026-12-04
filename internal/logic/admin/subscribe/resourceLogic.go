package subscribe

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	model "github.com/perfect-panel/server/internal/model/subscribeconfig"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/proxygroup"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

type ResourceLogic struct {
	Logger *zap.SugaredLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewResourceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResourceLogic {
	return &ResourceLogic{Logger: zap.S(), ctx: ctx, svcCtx: svcCtx}
}
func resourceError(action string, err error) error {
	if errors.Is(err, model.ErrBuiltinProxyGroup) || errors.Is(err, model.ErrMixedRuleSetSources) || errors.Is(err, model.ErrRuleSetReferenced) || errors.Is(err, model.ErrProxyGroupOrder) || errors.Is(err, proxygroup.ErrOptions) {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, err.Error())
	}
	return errors.Wrapf(xerr.NewErrCode(xerr.DatabaseQueryError), "%s: %v", action, err)
}
func marshalConfig(value map[string]interface{}) (string, error) {
	if value == nil {
		return "{}", nil
	}
	b, err := json.Marshal(value)
	return string(b), err
}
func parseConfig(value string) map[string]interface{} {
	var result map[string]interface{}
	if json.Unmarshal([]byte(value), &result) != nil || result == nil {
		return map[string]interface{}{}
	}
	return result
}
func ruleSetResponse(x *model.RuleSet) types.SubscribeRuleSet {
	return types.SubscribeRuleSet{Id: x.Id, Name: x.Name, Description: x.Description, Type: x.Type, URL: x.URL, Rules: x.Rules, Config: x.Config, Behavior: x.Behavior, Format: x.Format, Interval: x.Interval, Enabled: x.Enabled, CreatedAt: x.CreatedAt.UnixMilli(), UpdatedAt: x.UpdatedAt.UnixMilli()}
}
func proxyGroupResponse(x *model.ProxyGroup) types.SubscribeProxyGroup {
	return types.SubscribeProxyGroup{Id: x.Id, Name: x.Name, Description: x.Description, Type: x.Type, Config: parseConfig(x.Config), RuleSetIds: x.RuleSetIds, ParentId: x.ParentId, Sort: x.Sort, Preference: x.Preference, BuiltinKey: x.BuiltinKey, Enabled: x.Enabled, CreatedAt: x.CreatedAt.UnixMilli(), UpdatedAt: x.UpdatedAt.UnixMilli()}
}
func routeResponse(x *model.Route) types.SubscribeRoute {
	return types.SubscribeRoute{Id: x.Id, Name: x.Name, Description: x.Description, Type: x.Type, Config: parseConfig(x.Config), Enabled: x.Enabled, CreatedAt: x.CreatedAt.UnixMilli(), UpdatedAt: x.UpdatedAt.UnixMilli()}
}

func (l *ResourceLogic) CreateRuleSet(req *types.CreateSubscribeRuleSetRequest) (*types.SubscribeRuleSet, error) {
	x := &model.RuleSet{Name: req.Name, Description: req.Description, Type: req.Type, URL: req.URL, Rules: req.Rules, Config: req.Config, Behavior: req.Behavior, Format: req.Format, Interval: req.Interval, Enabled: req.Enabled}
	if err := l.svcCtx.Store.SubscribeConfig().CreateRuleSet(l.ctx, x); err != nil {
		return nil, resourceError("create rule set", err)
	}
	r := ruleSetResponse(x)
	return &r, nil
}
func (l *ResourceLogic) UpdateRuleSet(req *types.UpdateSubscribeRuleSetRequest) (*types.SubscribeRuleSet, error) {
	x := &model.RuleSet{Id: req.Id, Name: req.Name, Description: req.Description, Type: req.Type, URL: req.URL, Rules: req.Rules, Config: req.Config, Behavior: req.Behavior, Format: req.Format, Interval: req.Interval, Enabled: req.Enabled}
	if err := l.svcCtx.Store.SubscribeConfig().UpdateRuleSet(l.ctx, x); err != nil {
		return nil, resourceError("update rule set", err)
	}
	r := ruleSetResponse(x)
	return &r, nil
}
func (l *ResourceLogic) DeleteRuleSet(req *types.DeleteSubscribeRuleSetRequest) error {
	if err := l.svcCtx.Store.SubscribeConfig().DeleteRuleSet(l.ctx, req.Id); err != nil {
		return resourceError("delete rule set", err)
	}
	return nil
}
func (l *ResourceLogic) ListRuleSets(req *types.GetSubscribeRuleSetListRequest) (*types.GetSubscribeRuleSetListResponse, error) {
	n, items, err := l.svcCtx.Store.SubscribeConfig().ListRuleSets(l.ctx, req.Page, req.Size)
	if err != nil {
		return nil, resourceError("list rule sets", err)
	}
	r := &types.GetSubscribeRuleSetListResponse{Total: n, List: make([]types.SubscribeRuleSet, 0, len(items))}
	for _, x := range items {
		r.List = append(r.List, ruleSetResponse(x))
	}
	return r, nil
}

func (l *ResourceLogic) CreateProxyGroup(req *types.CreateSubscribeProxyGroupRequest) (*types.SubscribeProxyGroup, error) {
	cfg, err := marshalConfig(req.Config)
	if err != nil {
		return nil, fmt.Errorf("invalid proxy group config: %w", err)
	}
	x := &model.ProxyGroup{Name: req.Name, Description: req.Description, Type: req.Type, Config: cfg, RuleSetIds: req.RuleSetIds, ParentId: req.ParentId, Preference: req.Preference, BuiltinKey: req.BuiltinKey, Enabled: req.Enabled}
	if err := l.svcCtx.Store.SubscribeConfig().CreateProxyGroup(l.ctx, x); err != nil {
		return nil, resourceError("create proxy group", err)
	}
	r := proxyGroupResponse(x)
	return &r, nil
}
func (l *ResourceLogic) UpdateProxyGroup(req *types.UpdateSubscribeProxyGroupRequest) (*types.SubscribeProxyGroup, error) {
	cfg, err := marshalConfig(req.Config)
	if err != nil {
		return nil, fmt.Errorf("invalid proxy group config: %w", err)
	}
	x := &model.ProxyGroup{Id: req.Id, Name: req.Name, Description: req.Description, Type: req.Type, Config: cfg, RuleSetIds: req.RuleSetIds, ParentId: req.ParentId, Preference: req.Preference, BuiltinKey: req.BuiltinKey, Enabled: req.Enabled}
	if err := l.svcCtx.Store.SubscribeConfig().UpdateProxyGroup(l.ctx, x); err != nil {
		return nil, resourceError("update proxy group", err)
	}
	r := proxyGroupResponse(x)
	return &r, nil
}
func (l *ResourceLogic) DeleteProxyGroup(req *types.DeleteSubscribeProxyGroupRequest) error {
	if err := l.svcCtx.Store.SubscribeConfig().DeleteProxyGroup(l.ctx, req.Id); err != nil {
		return resourceError("delete proxy group", err)
	}
	return nil
}
func (l *ResourceLogic) SortProxyGroups(req *types.SortSubscribeProxyGroupsRequest) error {
	ids := make([]int64, 0, len(req.Ids))
	for _, raw := range req.Ids {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return resourceError("sort proxy groups", model.ErrProxyGroupOrder)
		}
		ids = append(ids, id)
	}
	if err := l.svcCtx.Store.SubscribeConfig().SortProxyGroups(l.ctx, req.ParentId, ids); err != nil {
		return resourceError("sort proxy groups", err)
	}
	return nil
}

func (l *ResourceLogic) ListProxyGroups(req *types.GetSubscribeProxyGroupListRequest) (*types.GetSubscribeProxyGroupListResponse, error) {
	n, items, err := l.svcCtx.Store.SubscribeConfig().ListProxyGroups(l.ctx, req.Page, req.Size)
	if err != nil {
		return nil, resourceError("list proxy groups", err)
	}
	r := &types.GetSubscribeProxyGroupListResponse{Total: n, List: make([]types.SubscribeProxyGroup, 0, len(items))}
	for _, x := range items {
		r.List = append(r.List, proxyGroupResponse(x))
	}
	return r, nil
}

func (l *ResourceLogic) CreateRoute(req *types.CreateSubscribeRouteRequest) (*types.SubscribeRoute, error) {
	cfg, err := marshalConfig(req.Config)
	if err != nil {
		return nil, fmt.Errorf("invalid route config: %w", err)
	}
	x := &model.Route{Name: req.Name, Description: req.Description, Type: req.Type, Config: cfg, Enabled: req.Enabled}
	if err := l.svcCtx.Store.SubscribeConfig().CreateRoute(l.ctx, x); err != nil {
		return nil, resourceError("create route", err)
	}
	r := routeResponse(x)
	return &r, nil
}
func (l *ResourceLogic) UpdateRoute(req *types.UpdateSubscribeRouteRequest) (*types.SubscribeRoute, error) {
	cfg, err := marshalConfig(req.Config)
	if err != nil {
		return nil, fmt.Errorf("invalid route config: %w", err)
	}
	x := &model.Route{Id: req.Id, Name: req.Name, Description: req.Description, Type: req.Type, Config: cfg, Enabled: req.Enabled}
	if err := l.svcCtx.Store.SubscribeConfig().UpdateRoute(l.ctx, x); err != nil {
		return nil, resourceError("update route", err)
	}
	r := routeResponse(x)
	return &r, nil
}
func (l *ResourceLogic) DeleteRoute(req *types.DeleteSubscribeRouteRequest) error {
	return l.svcCtx.Store.SubscribeConfig().DeleteRoute(l.ctx, req.Id)
}
func (l *ResourceLogic) ListRoutes(req *types.GetSubscribeRouteListRequest) (*types.GetSubscribeRouteListResponse, error) {
	n, items, err := l.svcCtx.Store.SubscribeConfig().ListRoutes(l.ctx, req.Page, req.Size)
	if err != nil {
		return nil, resourceError("list routes", err)
	}
	r := &types.GetSubscribeRouteListResponse{Total: n, List: make([]types.SubscribeRoute, 0, len(items))}
	for _, x := range items {
		r.List = append(r.List, routeResponse(x))
	}
	return r, nil
}
