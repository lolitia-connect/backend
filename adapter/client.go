package adapter

import (
	"bytes"
	"encoding/base64"
	"reflect"
	"text/template"
	"time"

	"github.com/Masterminds/sprig/v3"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/pkg/grouptree"
	"github.com/perfect-panel/server/pkg/proxygroup"
)

type Proxy struct {
	Sort   int
	Name   string
	Server string
	Port   uint16
	Type   string
	Tags   []string

	// Version/Network/ALPN are shared by the protocols that expose them; the
	// subscription templates read only the ones their protocol defines.
	Version  int      // Snell 5/6, TUIC 5, Nowhere 3
	Network  string   // Nowhere: mix/tcp/udp
	ALPN     []string // Nowhere: nw3
	Password string

	// Security Options
	Security          string
	SNI               string // Server Name Indication for TLS
	AllowInsecure     bool   // Allow insecure connections (skip certificate verification)
	Fingerprint       string // Client fingerprint for TLS connections
	RealityServerAddr string // Reality server address
	RealityServerPort int    // Reality server port
	RealityPrivateKey string // Reality private key for authentication
	RealityPublicKey  string // Reality public key for authentication
	RealityShortId    string // Reality short ID for authentication
	// Transport Options
	Transport   string // Transport protocol (e.g., ws, http, grpc)
	Host        string // For WebSocket/HTTP/HTTPS
	Path        string // For HTTP/HTTPS
	ServiceName string // For gRPC
	// Shadowsocks Options
	Method     string
	ServerKey  string // For Shadowsocks 2022
	UoT        bool   // UDP over TCP
	UoTVersion int    // UoT version (1 or 2)

	// ShadowsocksR Options
	SSRProtocol   string // SSR protocol (auth_chain_*)
	ProtocolParam string // SSR protocol parameter (user:pass)
	ObfsParam     string // SSR obfs parameter

	// Vmess/Vless/Trojan Options
	Flow string // Flow for Vmess/Vless/Trojan
	// Hysteria2 Options
	HopPorts     string // Comma-separated list of hop ports
	HopInterval  int    // Interval for hop ports in seconds
	ObfsPassword string // Obfuscation password for Hysteria2
	UpMbps       int    // Upload speed in Mbps
	DownMbps     int    // Download speed in Mbps

	// Tuic Options
	DisableSNI           bool   // Disable SNI
	ReduceRtt            bool   // Reduce RTT
	UDPRelayMode         string // UDP relay mode (e.g., "full", "partial")
	CongestionController string // Congestion controller (e.g., "cubic", "bbr")

	// AnyTLS
	PaddingScheme string

	// Mieru
	Multiplex string

	// Obfs
	Obfs     string // obfs, 'none', 'http', 'tls' for shadowsocks, SSR obfs name for shadowsocksr
	ObfsHost string // obfs host
	ObfsPath string // obfs path

	// Vless
	XhttpMode  string // xhttp mode
	XhttpExtra string // xhttp path

	// encryption
	Encryption              string // encryption，'none', 'mlkem768x25519plus'
	EncryptionMode          string // encryption mode，'native', 'xorpub', 'random'
	EncryptionRtt           string // encryption rtt，'0rtt', '1rtt'
	EncryptionTicket        string // encryption ticket
	EncryptionServerPadding string // encryption server padding
	EncryptionPrivateKey    string // encryption private key
	EncryptionClientPadding string // encryption client padding
	EncryptionPassword      string // encryption password

	// ECH
	EchEnable     bool   // ECH enable
	EchServerName string // ECH SNI

	Ratio           float64 // Traffic ratio, default is 1
	CertMode        string  // Certificate mode, `none`｜`http`｜`dns`｜`self`
	CertDNSProvider string  // DNS provider for certificate
	CertDNSEnv      string  // Environment for DNS provider
	CertPinSHA256   string  // SHA256 fingerprint of the self-signed certificate (lowercase hex)
}

type User struct {
	Password         string
	ExpiredAt        time.Time
	Download         int64
	Upload           int64
	Traffic          int64
	TrafficUnlimited bool
	SubscribeURL     string
}

type RuleSet struct {
	Id       int64
	Name     string
	Type     string
	URL      string
	Rules    []string
	Config   map[string]interface{}
	Behavior string
	Format   string
	Interval int
	Enabled  bool
}

type ProxyGroup struct {
	Id          int64
	Name        string
	Description string
	Type        string
	Config      map[string]interface{}
	RuleSetIds  []int64
	ParentId    *int64
	Sort        int
	Preference  string
	BuiltinKey  string
	Enabled     bool
}

type Route struct {
	Id          int64
	Name        string
	Description string
	Type        string
	Config      map[string]interface{}
	Enabled     bool
}

type Resources struct {
	RuleSets    []RuleSet
	ProxyGroups []ProxyGroup
	Routes      []Route
}

type Client struct {
	SiteName       string            // Name of the site
	SubscribeName  string            // Name of the subscription
	ClientTemplate string            // Template for the entire client configuration
	OutputFormat   string            // json, yaml, etc.
	Proxies        []Proxy           // List of proxy configurations
	UserInfo       User              // User information
	Params         map[string]string // Additional parameters
	Resources      Resources         // Shared rule sets and proxy groups selected for the template
}

func (c *Client) Build() ([]byte, error) {
	var buf bytes.Buffer
	functions := sprig.TxtFuncMap()
	for _, name := range []string{"env", "expandenv", "getHostByName"} {
		delete(functions, name)
	}
	ruleSetByID := func(id int64) *RuleSet {
		for i := range c.Resources.RuleSets {
			if c.Resources.RuleSets[i].Id == id {
				return &c.Resources.RuleSets[i]
			}
		}
		return nil
	}
	proxyGroupByID := func(id int64) *ProxyGroup {
		for i := range c.Resources.ProxyGroups {
			if c.Resources.ProxyGroups[i].Id == id {
				return &c.Resources.ProxyGroups[i]
			}
		}
		return nil
	}
	functions["ruleSetByID"] = ruleSetByID
	functions["proxyGroupByID"] = proxyGroupByID
	builtin := func(key string) *ProxyGroup {
		for i := range c.Resources.ProxyGroups {
			if c.Resources.ProxyGroups[i].BuiltinKey == key {
				return &c.Resources.ProxyGroups[i]
			}
		}
		return nil
	}
	functions["proxyGroupByBuiltin"] = builtin
	functions["proxyGroupFinal"] = func() string {
		for _, key := range []string{"final", "proxy", "direct"} {
			if g := builtin(key); g != nil && g.Enabled {
				return g.Name
			}
		}
		return "DIRECT"
	}
	proxyGroupOutlet := func(group ProxyGroup) string {
		current := group
		for current.ParentId != nil {
			parent := proxyGroupByID(*current.ParentId)
			if parent == nil {
				return ""
			}
			if parent.Enabled {
				return parent.Name
			}
			current = *parent
		}
		return ""
	}
	functions["proxyGroupParent"] = func(group ProxyGroup) *ProxyGroup {
		if group.ParentId == nil {
			return nil
		}
		return proxyGroupByID(*group.ParentId)
	}
	functions["proxyGroupOutlet"] = proxyGroupOutlet
	functions["ruleSetsForGroup"] = func(group ProxyGroup) []RuleSet {
		if group.BuiltinKey == "final" {
			return nil
		}
		result := make([]RuleSet, 0, len(group.RuleSetIds))
		for _, id := range group.RuleSetIds {
			if ruleSet := ruleSetByID(id); ruleSet != nil {
				result = append(result, *ruleSet)
			}
		}
		return result
	}
	functions["proxyGroupsInDisplayOrder"] = func() []ProxyGroup {
		return grouptree.Order(c.Resources.ProxyGroups, func(g ProxyGroup) (int64, *int64, int) {
			return g.Id, g.ParentId, grouptree.Position(g.BuiltinKey, g.Sort)
		}, false)
	}
	functions["proxyGroupsForParent"] = func(parentID int64) []ProxyGroup {
		result := make([]ProxyGroup, 0)
		for _, group := range c.Resources.ProxyGroups {
			if parentID == 0 {
				if group.ParentId == nil {
					result = append(result, group)
				}
				continue
			}
			if group.ParentId != nil && *group.ParentId == parentID {
				result = append(result, group)
			}
		}
		return result
	}
	functions["proxyNames"] = func(value interface{}) []string {
		names := make([]string, 0)
		appendName := func(proxy interface{}) {
			if fields, ok := proxy.(map[string]interface{}); ok {
				if name, ok := fields["Name"].(string); ok && name != "" {
					names = append(names, name)
				}
			}
		}
		switch proxies := value.(type) {
		case []map[string]interface{}:
			for _, proxy := range proxies {
				appendName(proxy)
			}
		case []interface{}:
			for _, proxy := range proxies {
				appendName(proxy)
			}
		}
		return names
	}
	targetsFor := func(group ProxyGroup, proxyNames []string) []string {
		if group.BuiltinKey == "direct" {
			if group.Enabled {
				return []string{"DIRECT"}
			}
			return []string{}
		}
		if group.BuiltinKey == "auto" {
			return append([]string{}, proxyNames...)
		}
		targets := make([]string, 0, len(proxyNames)+3)
		appendTarget := func(name string) {
			if name == "" {
				return
			}
			for _, target := range targets {
				if target == name {
					return
				}
			}
			targets = append(targets, name)
		}
		appendTarget(proxyGroupOutlet(group))
		proxyName, directName := "", ""
		for i := range c.Resources.ProxyGroups {
			if !c.Resources.ProxyGroups[i].Enabled {
				continue
			}
			switch c.Resources.ProxyGroups[i].BuiltinKey {
			case "proxy":
				proxyName = c.Resources.ProxyGroups[i].Name
			case "direct":
				directName = c.Resources.ProxyGroups[i].Name
			}
		}
		if group.BuiltinKey == "proxy" {
			if auto := builtin("auto"); auto != nil && auto.Enabled {
				appendTarget(auto.Name)
				appendTarget(directName)
			}
		} else if group.Preference == "direct-first" {
			appendTarget(directName)
			appendTarget(proxyName)
		} else {
			appendTarget(proxyName)
			appendTarget(directName)
		}
		for _, name := range proxyNames {
			appendTarget(name)
		}
		return targets
	}
	functions["proxyGroupTargets"] = targetsFor
	functions["clashProxyGroup"] = func(g ProxyGroup, nodes []string) map[string]any {
		return proxygroup.Clash(g.Name, g.Type, g.BuiltinKey, g.Config, targetsFor(g, nodes))
	}
	functions["singBoxProxyGroup"] = func(g ProxyGroup, nodes []string) map[string]any {
		targets := targetsFor(g, nodes)
		if len(targets) == 0 && g.BuiltinKey == "auto" {
			if direct := builtin("direct"); direct != nil {
				targets = []string{direct.Name}
			}
		}
		return proxygroup.SingBox(g.Name, g.Type, g.BuiltinKey, g.Config, targets)
	}
	tmpl, err := template.New("client").Funcs(functions).Parse(c.ClientTemplate)
	if err != nil {
		return nil, err
	}

	proxies := make([]map[string]interface{}, len(c.Proxies))
	for i, p := range prepareProxies(c.Proxies) {
		proxies[i] = StructToMap(p)
		password, err := node.ProtocolCredential(p.Type, c.UserInfo.Password)
		if err != nil {
			return nil, err
		}
		proxies[i]["Password"] = password
		for _, name := range []string{"RealityServerAddr", "RealityServerPort", "RealityPrivateKey", "EncryptionPrivateKey", "EncryptionServerPadding", "CertMode", "CertDNSProvider", "CertDNSEnv"} {
			delete(proxies[i], name)
		}
	}

	err = tmpl.Execute(&buf, map[string]interface{}{
		"SiteName":      c.SiteName,
		"SubscribeName": c.SubscribeName,
		"OutputFormat":  c.OutputFormat,
		"Proxies":       proxies,
		"UserInfo":      c.UserInfo,
		"Params":        c.Params,
		"RuleSets":      c.Resources.RuleSets,
		"ProxyGroups":   c.Resources.ProxyGroups,
		"Routes":        c.Resources.Routes,
		"Resources":     c.Resources,
	})
	if err != nil {
		return nil, err
	}

	result := buf.String()
	if c.OutputFormat == "base64" {
		encoded := base64.StdEncoding.EncodeToString([]byte(result))
		return []byte(encoded), nil
	}

	return buf.Bytes(), nil
}

func StructToMap(obj interface{}) map[string]interface{} {
	m := make(map[string]interface{})
	v := reflect.ValueOf(obj)
	t := reflect.TypeOf(obj)

	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		m[field.Name] = v.Field(i).Interface()
	}
	return m
}
