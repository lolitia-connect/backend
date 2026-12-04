package types

// Subscription resource types are intentionally shared by the admin APIs and
// the template context. A rule set defaults to the Clash list provider format.
type SubscribeRuleSet struct {
	Id          int64                  `json:"id,string"`
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Type        string                 `json:"type"`
	URL         string                 `json:"url"`
	Rules       []string               `json:"rules,omitempty"`
	Config      map[string]interface{} `json:"config"`
	Behavior    string                 `json:"behavior,omitempty"`
	Format      string                 `json:"format,omitempty"`
	Interval    int                    `json:"interval"`
	Enabled     bool                   `json:"enabled"`
	CreatedAt   int64                  `json:"created_at"`
	UpdatedAt   int64                  `json:"updated_at"`
}

type SubscribeProxyGroup struct {
	Id          int64                  `json:"id,string"`
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Type        string                 `json:"type"`
	Config      map[string]interface{} `json:"config"`
	RuleSetIds  []int64                `json:"rule_set_ids,omitempty"`
	ParentId    *int64                 `json:"parent_id,omitempty,string"`
	Sort        int                    `json:"sort"`
	Preference  string                 `json:"preference"`
	BuiltinKey  string                 `json:"builtin_key,omitempty"`
	Enabled     bool                   `json:"enabled"`
	CreatedAt   int64                  `json:"created_at"`
	UpdatedAt   int64                  `json:"updated_at"`
}

type SubscribeRoute struct {
	Id          int64                  `json:"id,string"`
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Type        string                 `json:"type"`
	Config      map[string]interface{} `json:"config"`
	Enabled     bool                   `json:"enabled"`
	CreatedAt   int64                  `json:"created_at"`
	UpdatedAt   int64                  `json:"updated_at"`
}

type CreateSubscribeRuleSetRequest struct {
	Name        string                 `json:"name" validate:"required"`
	Description string                 `json:"description,omitempty"`
	Type        string                 `json:"type,omitempty"`
	URL         string                 `json:"url"`
	Rules       []string               `json:"rules,omitempty"`
	Config      map[string]interface{} `json:"config"`
	Behavior    string                 `json:"behavior,omitempty"`
	Format      string                 `json:"format,omitempty"`
	Interval    int                    `json:"interval,omitempty"`
	Enabled     bool                   `json:"enabled"`
}
type UpdateSubscribeRuleSetRequest struct {
	CreateSubscribeRuleSetRequest
	Id int64 `json:"id,string" validate:"required"`
}
type DeleteSubscribeRuleSetRequest struct {
	Id int64 `json:"id,string" validate:"required"`
}
type GetSubscribeRuleSetListRequest struct {
	Page int `form:"page"`
	Size int `form:"size"`
}
type GetSubscribeRuleSetListResponse struct {
	Total int64              `json:"total"`
	List  []SubscribeRuleSet `json:"list"`
}

type CreateSubscribeProxyGroupRequest struct {
	Name        string                 `json:"name" validate:"required"`
	Description string                 `json:"description,omitempty"`
	Type        string                 `json:"type,omitempty"`
	Config      map[string]interface{} `json:"config"`
	RuleSetIds  []int64                `json:"rule_set_ids,omitempty"`
	ParentId    *int64                 `json:"parent_id,omitempty,string"`
	Preference  string                 `json:"preference,omitempty"`
	BuiltinKey  string                 `json:"builtin_key,omitempty"`
	Enabled     bool                   `json:"enabled"`
}
type UpdateSubscribeProxyGroupRequest struct {
	CreateSubscribeProxyGroupRequest
	Id int64 `json:"id,string" validate:"required"`
}
type DeleteSubscribeProxyGroupRequest struct {
	Id int64 `json:"id,string" validate:"required"`
}
type SortSubscribeProxyGroupsRequest struct {
	ParentId *int64   `json:"parent_id,omitempty,string"`
	Ids      []string `json:"ids"`
}

type GetSubscribeProxyGroupListRequest struct {
	Page int `form:"page"`
	Size int `form:"size"`
}
type GetSubscribeProxyGroupListResponse struct {
	Total int64                 `json:"total"`
	List  []SubscribeProxyGroup `json:"list"`
}

type CreateSubscribeRouteRequest struct {
	Name        string                 `json:"name" validate:"required"`
	Description string                 `json:"description,omitempty"`
	Type        string                 `json:"type,omitempty"`
	Config      map[string]interface{} `json:"config"`
	Enabled     bool                   `json:"enabled"`
}
type UpdateSubscribeRouteRequest struct {
	CreateSubscribeRouteRequest
	Id int64 `json:"id,string" validate:"required"`
}
type DeleteSubscribeRouteRequest struct {
	Id int64 `json:"id,string" validate:"required"`
}
type GetSubscribeRouteListRequest struct {
	Page int `form:"page"`
	Size int `form:"size"`
}
type GetSubscribeRouteListResponse struct {
	Total int64            `json:"total"`
	List  []SubscribeRoute `json:"list"`
}
