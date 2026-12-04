package adapter

import (
	"encoding/json"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestClientBuildClashResourceTemplateProducesValidYAML(t *testing.T) {
	parentID := int64(2)
	client := &Client{
		ClientTemplate: `proxy-groups:
{{ range $group := proxyGroupsInDisplayOrder }}{{ if $group.Enabled }}
  - name: {{ $group.Name | quote }}
    type: {{ $group.Type | default "select" }}
    proxies:
{{ range $target := proxyGroupTargets $group (proxyNames $.Proxies) }}
      - {{ $target | quote }}
{{ end }}{{ end }}{{ end }}
rule-providers:
{{ range $ruleSet := .RuleSets }}{{ if $ruleSet.Enabled }}
  {{ $ruleSet.Name | quote }}:
    type: {{ if $ruleSet.URL }}http{{ else }}inline{{ end }}
    behavior: {{ $ruleSet.Behavior | default "classical" }}
{{ if $ruleSet.URL }}    format: {{ $ruleSet.Format | default "text" }}
    url: {{ $ruleSet.URL | quote }}
    interval: {{ $ruleSet.Interval | default 86400 }}
{{ else }}    payload: {{ $ruleSet.Rules | default (list) | toJson }}
{{ end }}{{ end }}{{ end }}
rules:
{{ $fallback := proxyGroupFinal }}
{{- range $group := .ProxyGroups }}
{{- if $group.Enabled }}
{{- range $set := ruleSetsForGroup $group }}
{{- if $set.Enabled }}
  - {{ printf "RULE-SET,%s,%s" $set.Name $group.Name | quote }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
  - {{ printf "MATCH,%s" $fallback | quote }}
`,
		Proxies: []Proxy{{Name: "Node A", Type: "trojan"}},
		Resources: Resources{
			RuleSets: []RuleSet{
				{Id: 1, Name: "Remote", URL: "https://example.com/rules.list", Behavior: "classical", Format: "text", Interval: 3600, Enabled: true},
				{Id: 2, Name: "Manual", Rules: []string{"DOMAIN-SUFFIX,example.org"}, Behavior: "classical", Enabled: true},
				{Id: 4, Name: "Empty", Enabled: true},
			},
			ProxyGroups: []ProxyGroup{
				{Id: 3, Name: "Child", Type: "select", ParentId: &parentID, RuleSetIds: []int64{2, 1}, Preference: "direct-first", Enabled: true},
				{Id: 2, Name: "Main", Type: "select", RuleSetIds: []int64{1}, Enabled: true},
				{Id: 10, Name: "Proxy", Type: "select", BuiltinKey: "proxy", Enabled: true},
				{Id: 11, Name: "Direct", Type: "select", BuiltinKey: "direct", Enabled: true},
			},
		},
	}
	output, err := client.Build()
	if err != nil {
		t.Fatal(err)
	}

	var document struct {
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
		RuleProviders map[string]struct {
			Type    string   `yaml:"type"`
			URL     string   `yaml:"url"`
			Payload []string `yaml:"payload"`
		} `yaml:"rule-providers"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(output, &document); err != nil {
		t.Fatalf("rendered Clash YAML is invalid: %v\n%s", err, output)
	}
	if len(document.ProxyGroups) != 4 {
		t.Fatalf("proxy groups = %d, want 4", len(document.ProxyGroups))
	}
	if document.RuleProviders["Remote"].Type != "http" || document.RuleProviders["Remote"].URL == "" {
		t.Fatalf("remote rule provider = %#v", document.RuleProviders["Remote"])
	}
	manual := document.RuleProviders["Manual"]
	if manual.Type != "inline" || len(manual.Payload) != 1 || manual.Payload[0] != "DOMAIN-SUFFIX,example.org" {
		t.Fatalf("inline rule provider = %#v", manual)
	}
	if empty := document.RuleProviders["Empty"]; empty.Type != "inline" || empty.Payload == nil || len(empty.Payload) != 0 {
		t.Fatalf("empty local provider = %#v, want an empty payload list", empty)
	}
	if got := []string{document.ProxyGroups[0].Name, document.ProxyGroups[1].Name, document.ProxyGroups[2].Name, document.ProxyGroups[3].Name}; !slices.Equal(got, []string{"Direct", "Proxy", "Main", "Child"}) {
		t.Fatalf("groups in pinned panel order = %v", got)
	}
	if !slices.Equal(document.ProxyGroups[3].Proxies, []string{"Main", "Direct", "Proxy", "Node A"}) {
		t.Fatalf("child outlets = %v", document.ProxyGroups[3].Proxies)
	}
	wantRules := []string{"RULE-SET,Manual,Child", "RULE-SET,Remote,Child", "RULE-SET,Remote,Main", "MATCH,Proxy"}
	if !slices.Equal(document.Rules, wantRules) {
		t.Fatalf("rules = %v, want %v", document.Rules, wantRules)
	}
}

func TestNativeGroupOptionsAndFallback(t *testing.T) {
	client := &Client{
		ClientTemplate: `{{ $nodes := list "node" | toStrings }}{{ $clash := list }}{{ $sing := list }}{{ range $g := proxyGroupsInDisplayOrder }}{{ $clash = append $clash (clashProxyGroup $g $nodes) }}{{ $sing = append $sing (singBoxProxyGroup $g $nodes) }}{{ end }}{{ dict "clash" $clash "sing" $sing "final" proxyGroupFinal | toJson }}`,
		Resources: Resources{ProxyGroups: []ProxyGroup{
			{Id: 1, Name: "Catch all", BuiltinKey: "final", Type: "select", Config: map[string]any{"default": "node"}, Enabled: true},
			{Id: 2, Name: "Proxy", BuiltinKey: "proxy", Type: "select", Enabled: true},
			{Id: 3, Name: "Direct", BuiltinKey: "direct", Type: "select", Enabled: true},
			{Id: 4, Name: "Balance", Type: "load-balance", Config: map[string]any{"strategy": "round-robin"}, Enabled: true},
			{Id: 5, Name: "Fastest", BuiltinKey: "auto", Type: "url-test", Config: map[string]any{"interval": 120, "tolerance": 45, "idle_timeout": 900, "timeout": 5000}, Enabled: true},
		}},
	}
	out, err := client.Build()
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Clash, Sing []map[string]any
		Final       string
	}
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatal(err)
	}
	auto, sing := result.Clash[0], result.Sing[0]
	if auto["name"] != "Fastest" || auto["type"] != "url-test" || auto["hidden"] != true || auto["interval"] != float64(120) || auto["timeout"] != float64(5000) || auto["idle_timeout"] != nil || len(auto["proxies"].([]any)) != 1 {
		t.Fatalf("Clash Auto: %#v", auto)
	}
	if sing["type"] != "urltest" || sing["interval"] != "120s" || sing["idle_timeout"] != "900s" || sing["hidden"] != nil || sing["timeout"] != nil || sing["tolerance"] != float64(45) {
		t.Fatalf("sing-box Auto: %#v", sing)
	}
	if p := result.Clash[2]["proxies"].([]any); !slices.Equal(p, []any{"Fastest", "Direct", "node"}) {
		t.Fatalf("Proxy candidates: %v", p)
	}
	if result.Clash[3]["strategy"] != "round-robin" || result.Sing[3]["type"] != "selector" || result.Sing[3]["strategy"] != nil {
		t.Fatalf("load balance: %v %v", result.Clash[3], result.Sing[3])
	}
	if result.Clash[4]["name"] != result.Final || result.Sing[4]["tag"] != result.Final || result.Final != "Catch all" {
		t.Fatalf("Final: %#v", result)
	}
	if got := result.Clash[4]["proxies"].([]any); !slices.Equal(got, []any{"Proxy", "Direct", "node"}) || result.Clash[4]["default"] != nil {
		t.Fatalf("Clash selector should use group candidate order: %#v", result.Clash[4])
	}
	if result.Sing[4]["default"] != "node" || !slices.Equal(result.Sing[4]["outbounds"].([]any), []any{"Proxy", "Direct", "node"}) {
		t.Fatalf("sing-box selector default: %v", result.Sing[4])
	}
}

func TestClientResourceTemplateHelpers(t *testing.T) {
	rootID := int64(15)
	parentID := int64(20)
	client := &Client{
		ClientTemplate: `{{with $rule := ruleSetByID 2}}rule={{$rule.Name}};{{end}}` +
			`missing={{if ruleSetByID 99}}present{{else}}nil{{end}};` +
			`builtin={{(proxyGroupByBuiltin "proxy").Name}};` +
			`missing-group={{if proxyGroupByID 99}}present{{else}}nil{{end}};` +
			`parent={{with $p := proxyGroupParent (proxyGroupByID 30)}}{{$p.Name}}{{else}}none{{end}};` +
			`outlet={{proxyGroupOutlet (proxyGroupByID 30)}};` +
			`root={{range $g := proxyGroupsForParent 0}}{{$g.Name}},{{end}};` +
			`children={{range $g := proxyGroupsForParent 20}}{{$g.Name}},{{end}};` +
			`bound={{range $r := ruleSetsForGroup (proxyGroupByID 30)}}{{$r.Name}},{{end}};` +
			`proxy-targets={{join "," (proxyGroupTargets (proxyGroupByID 30) (proxyNames .Proxies))}};` +
			`list-proxy-names={{join "," (proxyNames (list (index .Proxies 0)))}};` +
			`direct-targets={{join "," (proxyGroupTargets (proxyGroupByID 40) (proxyNames .Proxies))}};`,
		Proxies: []Proxy{
			{Name: "Node A", Type: "trojan"},
			{Name: "Node B", Type: "vmess"},
		},
		Resources: Resources{
			RuleSets: []RuleSet{
				{Id: 1, Name: "First"},
				{Id: 2, Name: "Second"},
			},
			ProxyGroups: []ProxyGroup{
				{Id: 10, Name: "Proxy", BuiltinKey: "proxy", Enabled: true},
				{Id: 15, Name: "Root", Preference: "proxy-first", Enabled: true},
				{Id: 20, Name: "Parent", ParentId: &rootID, Preference: "direct-first", Enabled: false},
				{Id: 30, Name: "Child", ParentId: &parentID, Preference: "direct-first", RuleSetIds: []int64{2, 99}, Enabled: true},
				{Id: 40, Name: "Direct", BuiltinKey: "direct", Enabled: true},
			},
		},
	}
	output, err := client.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := "rule=Second;missing=nil;builtin=Proxy;missing-group=nil;parent=Parent;outlet=Root;root=Proxy,Root,Direct,;children=Child,;bound=Second,;proxy-targets=Root,Direct,Proxy,Node A,Node B;list-proxy-names=Node A;direct-targets=DIRECT;"
	if got := string(output); got != want {
		t.Fatalf("resource helper output = %q, want %q", got, want)
	}
}
