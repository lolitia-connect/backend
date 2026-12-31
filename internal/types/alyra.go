package types

type AlyraConfig struct {
	APIURL    string `json:"api_url"`
	HasAPIKey bool   `json:"has_api_key"`
}

type UpdateAlyraConfigRequest struct {
	APIURL string `json:"api_url" validate:"required,max=512"`
	APIKey string `json:"api_key,omitempty" validate:"max=512"`
}

type AlyraSession struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Status  string `json:"status"`
	GroupID string `json:"group_id"`
}

type AlyraForward struct {
	ID                     string         `json:"id"`
	Name                   string         `json:"name"`
	TargetType             string         `json:"target_type,omitempty"`
	GroupName              string         `json:"group_name,omitempty"`
	TeamID                 string         `json:"team_id,omitempty"`
	ChainID                string         `json:"chain_id"`
	ChainName              string         `json:"chain_name"`
	EntryGroupID           string         `json:"entry_group_id,omitempty"`
	Protocol               string         `json:"protocol"`
	TargetHost             string         `json:"target_host"`
	TargetPort             int            `json:"target_port"`
	Enabled                bool           `json:"enabled"`
	Paused                 bool           `json:"paused"`
	ProxyProtocolV2        bool           `json:"proxy_protocol_v2"`
	IncludeSvcID           bool           `json:"include_svc_id"`
	ProxyProtocolReady     bool           `json:"proxy_protocol_ready"`
	ProxyProtocolSupported bool           `json:"proxy_protocol_supported"`
	Sessions               []AlyraSession `json:"sessions"`
}

type AlyraChain struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AlyraEntryGroup struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ListenHost string `json:"listen_host"`
	PortStart  int    `json:"port_start"`
	PortEnd    int    `json:"port_end"`
}

type GetAlyraBindingRequest struct {
	NodeID int64 `form:"node_id" validate:"gt=0"`
}

type AlyraNodeEntry struct {
	Binding *AlyraBinding `json:"binding,omitempty"`
	Address string        `json:"address"`
	Port    uint16        `json:"port"`
}

type AlyraBinding struct {
	VerifySvcID      bool   `json:"verify_svc_id"`
	SvcIDPending     bool   `json:"svc_id_pending,omitempty"`
	TargetPortManual bool   `json:"target_port_manual"`
	NodeID           int64  `json:"node_id,string"`
	APIURL           string `json:"api_url"`
	ForwardID        string `json:"forward_id"`
	SessionID        string `json:"session_id"`
}

type AlyraState struct {
	Error    string            `json:"error,omitempty"`
	APIURL   string            `json:"api_url"`
	Forwards []AlyraForward    `json:"forwards"`
	Chains   []AlyraChain      `json:"chains"`
	Groups   []AlyraEntryGroup `json:"groups"`
	Bindings []AlyraBinding    `json:"bindings"`
}

type BindAlyraRequest struct {
	VerifySvcID *bool  `json:"verify_svc_id,omitempty"`
	NodeID      int64  `json:"node_id,string" validate:"gt=0"`
	ForwardID   string `json:"forward_id" validate:"required,max=128"`
	SessionID   string `json:"session_id" validate:"required,max=128"`
}

type UnbindAlyraRequest struct {
	NodeID int64 `json:"node_id,string" validate:"gt=0"`
}

type AlyraBindingUpdate struct {
	VerifySvcID      *bool               `json:"verify_svc_id,omitempty"`
	Action           string              `json:"action" validate:"oneof=bind unbind sync create"`
	Create           *CreateAlyraForward `json:"create,omitempty"`
	TargetPortManual *bool               `json:"target_port_manual,omitempty"`
	TargetPort       *uint16             `json:"target_port,omitempty" validate:"omitempty,gt=0"`
	GroupName        *string             `json:"group_name,omitempty" validate:"omitempty,max=255"`
	ForwardID        string              `json:"forward_id,omitempty" validate:"max=128"`
	SessionID        string              `json:"session_id,omitempty" validate:"max=128"`
}

type DeleteAlyraForwardRequest struct {
	ForwardID string `json:"forward_id" validate:"required,max=128"`
}

type SyncAlyraRequest struct {
	VerifySvcID *bool `json:"verify_svc_id,omitempty"`
	NodeID      int64 `json:"node_id,string,omitempty" validate:"gte=0"`
}

type AlyraSyncError struct {
	NodeID  int64  `json:"node_id,string"`
	Message string `json:"message"`
}

type AlyraSyncResponse struct {
	Updated int              `json:"updated"`
	Errors  []AlyraSyncError `json:"errors"`
}

type CreateAlyraForward struct {
	VerifySvcID      *bool  `json:"verify_svc_id,omitempty"`
	GroupName        string `json:"group_name,omitempty" validate:"max=255"`
	ChainID          string `json:"chain_id" validate:"required,max=128"`
	EntryGroupID     string `json:"entry_group_id" validate:"required,max=128"`
	Protocol         string `json:"protocol" validate:"oneof=tcp udp tcp_udp"`
	TargetHost       string `json:"target_host" validate:"required,max=255"`
	TargetPort       int    `json:"target_port" validate:"gte=1,lte=65535"`
	TargetPortManual bool   `json:"target_port_manual,omitempty"`
	RequestedPort    int    `json:"requested_port" validate:"gte=0,lte=65535"`
}

type AlyraNodeOptions struct {
	VerifySvcID      *bool               `json:"verify_svc_id,omitempty"`
	TargetPortManual bool                `json:"target_port_manual,omitempty"`
	TargetPort       *uint16             `json:"target_port,omitempty" validate:"omitempty,gt=0"`
	GroupName        *string             `json:"group_name,omitempty" validate:"omitempty,max=255"`
	ForwardID        string              `json:"forward_id,omitempty" validate:"max=128"`
	SessionID        string              `json:"session_id,omitempty" validate:"max=128"`
	Create           *CreateAlyraForward `json:"create,omitempty"`
}
