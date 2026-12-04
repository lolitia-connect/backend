package subscribe

import (
	logic "github.com/perfect-panel/server/internal/logic/admin/subscribe"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/hertzx"
	"github.com/perfect-panel/server/pkg/result"
)

func CreateSubscribeRuleSetHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.CreateSubscribeRuleSetRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).CreateRuleSet(&req)
		result.HttpResult(c, resp, err)
	}
}
func UpdateSubscribeRuleSetHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.UpdateSubscribeRuleSetRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).UpdateRuleSet(&req)
		result.HttpResult(c, resp, err)
	}
}
func DeleteSubscribeRuleSetHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.DeleteSubscribeRuleSetRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		err := logic.NewResourceLogic(c.Request.Context(), svcCtx).DeleteRuleSet(&req)
		result.HttpResult(c, nil, err)
	}
}
func GetSubscribeRuleSetListHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.GetSubscribeRuleSetListRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).ListRuleSets(&req)
		result.HttpResult(c, resp, err)
	}
}

func CreateSubscribeProxyGroupHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.CreateSubscribeProxyGroupRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).CreateProxyGroup(&req)
		result.HttpResult(c, resp, err)
	}
}
func UpdateSubscribeProxyGroupHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.UpdateSubscribeProxyGroupRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).UpdateProxyGroup(&req)
		result.HttpResult(c, resp, err)
	}
}
func DeleteSubscribeProxyGroupHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.DeleteSubscribeProxyGroupRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		err := logic.NewResourceLogic(c.Request.Context(), svcCtx).DeleteProxyGroup(&req)
		result.HttpResult(c, nil, err)
	}
}
func SortSubscribeProxyGroupsHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.SortSubscribeProxyGroupsRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		err := logic.NewResourceLogic(c.Request.Context(), svcCtx).SortProxyGroups(&req)
		result.HttpResult(c, nil, err)
	}
}

func GetSubscribeProxyGroupListHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.GetSubscribeProxyGroupListRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).ListProxyGroups(&req)
		result.HttpResult(c, resp, err)
	}
}

func CreateSubscribeRouteHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.CreateSubscribeRouteRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).CreateRoute(&req)
		result.HttpResult(c, resp, err)
	}
}
func UpdateSubscribeRouteHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.UpdateSubscribeRouteRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).UpdateRoute(&req)
		result.HttpResult(c, resp, err)
	}
}
func DeleteSubscribeRouteHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.DeleteSubscribeRouteRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		if err := svcCtx.Validate(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		err := logic.NewResourceLogic(c.Request.Context(), svcCtx).DeleteRoute(&req)
		result.HttpResult(c, nil, err)
	}
}
func GetSubscribeRouteListHandler(svcCtx *svc.ServiceContext) func(*hertzx.Context) {
	return func(c *hertzx.Context) {
		var req types.GetSubscribeRouteListRequest
		if err := c.ShouldBind(&req); err != nil {
			result.ParamErrorResult(c, err)
			return
		}
		resp, err := logic.NewResourceLogic(c.Request.Context(), svcCtx).ListRoutes(&req)
		result.HttpResult(c, resp, err)
	}
}
