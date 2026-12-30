package config

import (
	"encoding/json"

	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/orm"
	tracepkg "github.com/perfect-panel/server/pkg/trace"
)

type Config struct {
	Model          string              `yaml:"Model" default:"prod"`
	Host           string              `yaml:"Host" default:"0.0.0.0"`
	Port           int                 `yaml:"Port" default:"8080"`
	Debug          bool                `yaml:"Debug" default:"false"`
	TrustedProxies []string            `yaml:"TrustedProxies"`
	AllowedOrigins []string            `yaml:"AllowedOrigins"`
	HTTP           HTTPConfig          `yaml:"HTTP"`
	GeoIP          GeoIPConfig         `yaml:"GeoIP"`
	Transport      TransportConfig     `yaml:"Transport"`
	TLS            TLS                 `yaml:"TLS"`
	JwtAuth        JwtAuth             `yaml:"JwtAuth"`
	Logger         logging.LogConf     `yaml:"Logger"`
	Trace          tracepkg.Config     `yaml:"Trace"`
	Database       orm.Config          `yaml:"Database"`
	MySQL          *orm.Config         `yaml:"MySQL,omitempty"` // Deprecated: use Database.
	Redis          RedisConfig         `yaml:"Redis"`
	Site           SiteConfig          `yaml:"Site"`
	Node           NodeConfig          `yaml:"Node"`
	Mobile         MobileConfig        `yaml:"Mobile"`
	Email          EmailConfig         `yaml:"Email"`
	Device         DeviceConfig        `yaml:"device"`
	Verify         Verify              `yaml:"Verify"`
	VerifyCode     VerifyCode          `yaml:"VerifyCode"`
	Register       RegisterConfig      `yaml:"Register"`
	Subscribe      SubscribeConfig     `yaml:"Subscribe"`
	EdgeSubscribe  EdgeSubscribeConfig `yaml:"EdgeSubscribe"`
	Invite         InviteConfig        `yaml:"Invite"`
	Telegram       Telegram            `yaml:"Telegram"`
	Log            Log                 `yaml:"Log"`
	Currency       Currency            `yaml:"Currency"`
	Plugin         PluginConfig        `yaml:"Plugin"`
	Administrator  AdministratorConfig `yaml:"Administrator"`
}

type AdministratorConfig struct {
	Email    string `yaml:"Email" default:"admin@ppanel.dev"`
	Password string `yaml:"Password,omitempty"`
}

type RedisConfig struct {
	Host         string `yaml:"Host" default:"localhost:6379"`
	Pass         string `yaml:"Pass" default:""`
	DB           int    `yaml:"DB" default:"0"`
	PoolSize     int    `yaml:"PoolSize" default:"100"`    // 连接池大小（最大连接数）
	MinIdleConns int    `yaml:"MinIdleConns" default:"10"` // 最小空闲连接数
	MaxRetries   int    `yaml:"MaxRetries" default:"3"`    // 最大重试次数
	PoolTimeout  int    `yaml:"PoolTimeout" default:"4"`   // 连接池超时时间（秒）
	IdleTimeout  int    `yaml:"IdleTimeout" default:"300"` // 空闲连接超时时间（秒）
	MaxConnAge   int    `yaml:"MaxConnAge" default:"0"`    // 连接最大生命周期（秒），0表示不限制
	DialTimeout  int    `yaml:"DialTimeout" default:"5"`   // 连接超时时间（秒）
	ReadTimeout  int    `yaml:"ReadTimeout" default:"3"`   // 读超时时间（秒）
	WriteTimeout int    `yaml:"WriteTimeout" default:"3"`  // 写超时时间（秒）
}

type TransportConfig struct {
	Driver string `yaml:"Driver" default:"hertz"`
}

var DefaultTrustedProxies = []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}

type HTTPConfig struct {
	ReadTimeoutSeconds  int `yaml:"ReadTimeoutSeconds" default:"180"`
	WriteTimeoutSeconds int `yaml:"WriteTimeoutSeconds" default:"0"`
	IdleTimeoutSeconds  int `yaml:"IdleTimeoutSeconds" default:"180"`
	MaxRequestBodyMB    int `yaml:"MaxRequestBodyMB" default:"4"`
}

type GeoIPConfig struct {
	Path        string `yaml:"Path" default:"./cache/GeoLite2-City.mmdb"`
	Download    bool   `yaml:"Download" default:"true"`
	DownloadURL string `yaml:"DownloadURL"`
	SHA256      string `yaml:"SHA256"`
	Required    bool   `yaml:"Required" default:"false"`
}

type JwtAuth struct {
	AccessSecret string `yaml:"AccessSecret"`
	AccessExpire int64  `yaml:"AccessExpire" default:"604800"`
}

type Verify struct {
	TurnstileSiteKey    string `yaml:"TurnstileSiteKey" default:""`
	TurnstileSecret     string `yaml:"TurnstileSecret" default:""`
	LoginVerify         bool   `yaml:"LoginVerify" default:"false"`
	RegisterVerify      bool   `yaml:"RegisterVerify" default:"false"`
	ResetPasswordVerify bool   `yaml:"ResetPasswordVerify" default:"false"`
}

type SubscribeConfig struct {
	SingleModel     bool   `yaml:"SingleModel" default:"false"`
	SubscribePath   string `yaml:"SubscribePath" default:"/v1/subscribe/config"`
	SubscribeDomain string `yaml:"SubscribeDomain" default:""`
	PanDomain       bool   `yaml:"PanDomain" default:"false"`
	UserAgentLimit  bool   `yaml:"UserAgentLimit" default:"false"`
	UserAgentList   string `yaml:"UserAgentList" default:""`
	ShowTutorial    bool   `yaml:"ShowTutorial" default:"true"`
	// ProfileUpdateInterval and ProfileWebPageURL are surfaced to clients that
	// refresh a subscription profile on their own schedule; 0/empty means the
	// field is omitted from the response.
	ProfileUpdateInterval int64  `yaml:"ProfileUpdateInterval" default:"0"`
	ProfileWebPageURL     string `yaml:"ProfileWebPageURL" default:""`
}

// EdgeSubscribeConfig enables the signed Edge Manifest API, a private contract
// consumed by a trusted renderer (currently a Cloudflare Worker). It is disabled
// by default because enabling it exposes an HMAC-authenticated endpoint that
// mints user credentials.
type EdgeSubscribeConfig struct {
	Enabled             bool                     `yaml:"Enabled" default:"false"`
	MaxClockSkewSeconds int64                    `yaml:"MaxClockSkewSeconds" default:"0"`
	Keys                []EdgeSubscribeAccessKey `yaml:"Keys"`
}

// EdgeSubscribeAccessKey is one HMAC credential. Secret is shared with the
// renderer and must be rotated by adding a new key before removing the old one.
type EdgeSubscribeAccessKey struct {
	ID     string `yaml:"ID"`
	Secret string `yaml:"Secret"`
}

type RegisterConfig struct {
	StopRegister            bool   `yaml:"StopRegister" default:"false"`
	EnableTrial             bool   `yaml:"EnableTrial" default:"false"`
	TrialSubscribe          int64  `yaml:"TrialSubscribe" default:"0"`
	TrialTime               int64  `yaml:"TrialTime" default:"0"`
	TrialTimeUnit           string `yaml:"TrialTimeUnit" default:""`
	IpRegisterLimit         int64  `yaml:"IpRegisterLimit" default:"0"`
	IpRegisterLimitDuration int64  `yaml:"IpRegisterLimitDuration" default:"0"`
	EnableIpRegisterLimit   bool   `yaml:"EnableIpRegisterLimit" default:"false"`
	DeviceLimit             int64  `yaml:"DeviceLimit" default:"5"`
}

type EmailConfig struct {
	Enable                     bool   `yaml:"Enable" default:"true"`
	Platform                   string `yaml:"platform"`
	PlatformConfig             string `yaml:"platform_config"`
	EnableVerify               bool   `yaml:"enable_verify"`
	EnableNotify               bool   `yaml:"enable_notify"`
	EnableDomainSuffix         bool   `yaml:"enable_domain_suffix"`
	DomainSuffixList           string `yaml:"domain_suffix_list"`
	VerifyEmailTemplate        string `yaml:"verify_email_template"`
	ExpirationEmailTemplate    string `yaml:"expiration_email_template"`
	MaintenanceEmailTemplate   string `yaml:"maintenance_email_template"`
	TrafficExceedEmailTemplate string `yaml:"traffic_exceed_email_template"`
	VerifyEmailSubject         string `yaml:"verify_email_subject"`
	ExpirationEmailSubject     string `yaml:"expiration_email_subject"`
	MaintenanceEmailSubject    string `yaml:"maintenance_email_subject"`
	TrafficExceedEmailSubject  string `yaml:"traffic_exceed_email_subject"`
}

type MobileConfig struct {
	Enable          bool     `yaml:"Enable" default:"true"`
	Platform        string   `yaml:"platform"`
	PlatformConfig  string   `yaml:"platform_config"`
	EnableVerify    bool     `yaml:"enable_verify"`
	EnableWhitelist bool     `yaml:"enable_whitelist"`
	Whitelist       []string `yaml:"whitelist"`
}

type DeviceConfig struct {
	Enable         bool   `yaml:"enable" default:"true"`
	ShowAds        bool   `yaml:"show_ads"`
	EnableSecurity bool   `yaml:"enable_security"`
	OnlyRealDevice bool   `yaml:"only_real_device"`
	SecuritySecret string `yaml:"security_secret"`
}

type SiteConfig struct {
	Host       string `yaml:"Host" default:""`
	SiteName   string `yaml:"SiteName" default:""`
	SiteDesc   string `yaml:"SiteDesc" default:""`
	SiteLogo   string `yaml:"SiteLogo" default:""`
	Keywords   string `yaml:"Keywords" default:""`
	CustomHTML string `yaml:"CustomHTML" default:""`
	CustomData string `yaml:"CustomData" default:""`
}

type NodeConfig struct {
	NodeSecret             string         `yaml:"NodeSecret" default:""`
	NodePullInterval       int64          `yaml:"NodePullInterval" default:"60"`
	NodePushInterval       int64          `yaml:"NodePushInterval" default:"60"`
	TrafficReportThreshold int64          `yaml:"TrafficReportThreshold" default:"0"`
	IPStrategy             string         `yaml:"IPStrategy" default:""`
	DNS                    []NodeDNS      `yaml:"DNS"`
	Block                  []string       `yaml:"Block" `
	Outbound               []NodeOutbound `yaml:"Outbound"`
}

func (n *NodeConfig) Marshal() ([]byte, error) {
	type Alias NodeConfig
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(n),
	})
}

func (n *NodeConfig) Unmarshal(data []byte) error {
	type Alias NodeConfig
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(n),
	}
	return json.Unmarshal(data, &aux)
}

type NodeDNS struct {
	Proto   string   `json:"proto"`
	Address string   `json:"address"`
	Domains []string `json:"domains"`
}

func (n *NodeDNS) Marshal() ([]byte, error) {
	type Alias NodeDNS
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(n),
	})
}

func (n *NodeDNS) Unmarshal(data []byte) error {
	type Alias NodeDNS
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(n),
	}
	return json.Unmarshal(data, &aux)
}

type NodeOutbound struct {
	Name                 string   `json:"name"`
	Protocol             string   `json:"protocol"`
	Address              string   `json:"address"`
	Port                 int64    `json:"port"`
	User                 string   `json:"user,omitempty"`
	Password             string   `json:"password"`
	UUID                 string   `json:"uuid,omitempty"`
	Cipher               string   `json:"cipher,omitempty"`
	Security             string   `json:"security,omitempty"`
	SNI                  string   `json:"sni,omitempty"`
	AllowInsecure        bool     `json:"allow_insecure,omitempty"`
	Fingerprint          string   `json:"fingerprint,omitempty"`
	Transport            string   `json:"transport,omitempty"`
	Host                 string   `json:"host,omitempty"`
	Path                 string   `json:"path,omitempty"`
	ServiceName          string   `json:"service_name,omitempty"`
	Flow                 string   `json:"flow,omitempty"`
	UoT                  bool     `json:"uot,omitempty"`
	UoTVersion           int      `json:"uot_version,omitempty"`
	CongestionController string   `json:"congestion_controller,omitempty"`
	UDPStream            bool     `json:"udp_stream,omitempty"`
	ReduceRtt            bool     `json:"reduce_rtt,omitempty"`
	Heartbeat            int      `json:"heartbeat,omitempty"`
	RealityPublicKey     string   `json:"reality_public_key,omitempty"`
	RealityShortId       string   `json:"reality_short_id,omitempty"`
	SpiderX              string   `json:"spider_x,omitempty"`
	Settings             string   `json:"settings,omitempty"`
	StreamSettings       string   `json:"stream_settings,omitempty"`
	Rules                []string `json:"rules"`
}

func (n *NodeOutbound) Marshal() ([]byte, error) {
	type Alias NodeOutbound
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(n),
	})
}

type File struct {
	Host           string              `yaml:"Host" default:"0.0.0.0"`
	Port           int                 `yaml:"Port" default:"8080"`
	Transport      TransportConfig     `yaml:"Transport"`
	TLS            TLS                 `yaml:"TLS"`
	Debug          bool                `yaml:"Debug" default:"true"`
	TrustedProxies []string            `yaml:"TrustedProxies"`
	AllowedOrigins []string            `yaml:"AllowedOrigins"`
	HTTP           HTTPConfig          `yaml:"HTTP"`
	GeoIP          GeoIPConfig         `yaml:"GeoIP"`
	JwtAuth        JwtAuth             `yaml:"JwtAuth"`
	Logger         logging.LogConf     `yaml:"Logger"`
	Database       orm.Config          `yaml:"Database"`
	MySQL          *orm.Config         `yaml:"MySQL,omitempty"` // Deprecated: use Database.
	Redis          RedisConfig         `yaml:"Redis"`
	Administrator  AdministratorConfig `yaml:"Administrator"`
}

func (c Config) DatabaseConfig() orm.Config {
	if hasDatabaseConfig(c.Database) {
		return c.Database
	}
	if c.MySQL != nil {
		return *c.MySQL
	}
	return c.Database
}

func (c *Config) SetDatabaseConfig(cfg orm.Config) {
	c.Database = cfg
	c.MySQL = nil
}

func (f File) DatabaseConfig() orm.Config {
	if hasDatabaseConfig(f.Database) {
		return f.Database
	}
	if f.MySQL != nil {
		return *f.MySQL
	}
	return f.Database
}

func (f *File) SetDatabaseConfig(cfg orm.Config) {
	f.Database = cfg
	f.MySQL = nil
}

func hasDatabaseConfig(cfg orm.Config) bool {
	return cfg.Addr != "" || cfg.Dbname != "" || cfg.Username != "" || cfg.Password != ""
}

type InviteConfig struct {
	ForcedInvite       bool  `yaml:"ForcedInvite" default:"false"`
	ReferralPercentage int64 `yaml:"ReferralPercentage" default:"0"`
	OnlyFirstPurchase  bool  `yaml:"OnlyFirstPurchase" default:"false"`
}

type Telegram struct {
	Enable        bool   `yaml:"Enable" default:"false"`
	BotID         int64  `yaml:"BotID" default:""`
	BotName       string `yaml:"BotName" default:""`
	BotToken      string `yaml:"BotToken" default:""`
	EnableNotify  bool   `yaml:"EnableNotify" default:"false"`
	WebHookDomain string `yaml:"WebHookDomain" default:""`
}

type TLS struct {
	Enable   bool   `yaml:"Enable" default:"false"`
	CertFile string `yaml:"CertFile" default:""`
	KeyFile  string `yaml:"KeyFile" default:""`
}

type VerifyCode struct {
	ExpireTime int64 `yaml:"ExpireTime" default:"300"`
	Limit      int64 `yaml:"Limit" default:"15"`
	Interval   int64 `yaml:"Interval" default:"60"`
}

type Log struct {
	AutoClear bool  `yaml:"AutoClear" default:"true"`
	ClearDays int64 `yaml:"ClearDays" default:"7"`
}

type NodeDBConfig struct {
	NodeSecret             string
	NodePullInterval       int64
	NodePushInterval       int64
	SSEHeartbeatInterval   int64
	TrafficReportThreshold int64
	IPStrategy             string
	DNS                    string
	Block                  string
	Outbound               string
}

type Currency struct {
	Unit      string `yaml:"Unit" default:"USD"`
	Symbol    string `yaml:"Symbol" default:"$"`
	AccessKey string `yaml:"AccessKey" default:""`
}

type PluginConfig struct {
	Enabled     bool     `yaml:"Enabled" default:"true"`
	Directory   string   `yaml:"Directory" default:"plugins"`
	MaxMemoryMB int64    `yaml:"MaxMemoryMB" default:"64"`
	TimeoutSec  int64    `yaml:"TimeoutSec" default:"30"`
	AllowList   []string `yaml:"AllowList"` // 允许加载的插件名列表（空=全部允许）
	BlockList   []string `yaml:"BlockList"` // 禁止加载的插件名列表
}
