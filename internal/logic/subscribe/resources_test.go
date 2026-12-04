package subscribe

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/perfect-panel/server/adapter"
	admin "github.com/perfect-panel/server/internal/logic/admin/subscribe"
	"github.com/perfect-panel/server/internal/model/client"
	"github.com/perfect-panel/server/internal/model/subscribeconfig"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/stretchr/testify/require"
)

func TestRuleSetWritesKeepOnlyTheSelectedSource(t *testing.T) {
	f := newDeliveryFixture(t)
	ctx, db := t.Context(), f.service.Ent.SubscribeRuleSet
	logic := admin.NewResourceLogic(ctx, f.service)
	const url = "https://example.org/home.list"
	req := types.CreateSubscribeRuleSetRequest{Name: "Home", URL: " " + url + " ", Rules: []string{"DOMAIN,home.example"}, Enabled: true}
	_, err := logic.CreateRuleSet(&req)
	var invalid *xerr.CodeError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, xerr.InvalidParams, invalid.GetErrCode())
	require.Zero(t, db.Query().CountX(ctx))

	req.Rules = []string{"\t"}
	remote, err := logic.CreateRuleSet(&req)
	require.NoError(t, err)
	require.Equal(t, url, remote.URL)
	require.Empty(t, remote.Rules)
	require.Equal(t, "classical", remote.Behavior)
	require.Equal(t, "text", remote.Format)

	update := types.UpdateSubscribeRuleSetRequest{Id: remote.Id, CreateSubscribeRuleSetRequest: req}
	update.Rules = []string{" +.home.example ", ""}
	update.Behavior = "domain"
	_, err = logic.UpdateRuleSet(&update)
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, xerr.InvalidParams, invalid.GetErrCode())
	before := db.GetX(ctx, remote.Id)
	require.Equal(t, url, before.URL)
	require.Empty(t, before.Rules)
	require.Equal(t, "classical", before.Behavior)

	update.URL, update.Format, update.Interval = "", "yaml", 123
	_, err = logic.UpdateRuleSet(&update)
	require.NoError(t, err)
	local := db.GetX(ctx, remote.Id)
	require.Equal(t, []string{"+.home.example"}, local.Rules)
	require.Equal(t, "domain", local.Behavior)
	require.Empty(t, local.URL)
	require.Empty(t, local.Format)
	require.Zero(t, local.Interval)

	update.URL, update.Rules = url, nil
	_, err = logic.UpdateRuleSet(&update)
	require.NoError(t, err)
	restored := db.GetX(ctx, remote.Id)
	require.Empty(t, restored.Rules)
	require.Equal(t, url, restored.URL)
	require.Equal(t, "yaml", restored.Format)
	require.Equal(t, 123, restored.Interval)
}

func TestLegacyMixedRuleSetUsesRemoteSourceInListAndTemplate(t *testing.T) {
	f := newDeliveryFixture(t)
	ctx := t.Context()
	legacy := f.service.Ent.SubscribeRuleSet.Create().SetName("Legacy").SetURL("https://example.org/legacy").
		SetRules([]string{"old.example"}).SetConfig(map[string]interface{}{}).SetBehavior("domain").SaveX(ctx)
	list, err := admin.NewResourceLogic(ctx, f.service).ListRuleSets(&types.GetSubscribeRuleSetListRequest{})
	require.NoError(t, err)
	require.Len(t, list.List, 1)
	require.Equal(t, legacy.URL, list.List[0].URL)
	require.Equal(t, "domain", list.List[0].Behavior)
	require.Empty(t, list.List[0].Rules)
	resources, err := ResourcesForApplication(ctx, f.service.Store, &client.SubscribeApplication{RuleSetIds: []int64{legacy.ID}})
	require.NoError(t, err)
	require.Len(t, resources.RuleSets, 1)
	require.Equal(t, legacy.URL, resources.RuleSets[0].URL)
	require.Empty(t, resources.RuleSets[0].Rules)
}

func TestSiblingSortChangesFirstMatchWithoutDetachingDescendants(t *testing.T) {
	f := newDeliveryFixture(t)
	ctx := t.Context()
	logic := admin.NewResourceLogic(ctx, f.service)
	create := func(name string, parent *int64) *types.SubscribeProxyGroup {
		rule, err := logic.CreateRuleSet(&types.CreateSubscribeRuleSetRequest{Name: name, Rules: []string{"DOMAIN,shared.example"}, Enabled: true})
		require.NoError(t, err)
		g, err := logic.CreateProxyGroup(&types.CreateSubscribeProxyGroupRequest{Name: name, ParentId: parent, RuleSetIds: []int64{rule.Id}, Enabled: true})
		require.NoError(t, err)
		return g
	}
	parent := create("Media", nil)
	other := create("Early", nil)
	child := create("Film", &parent.Id)
	leaf := create("Premieres", &child.Id)
	sibling := create("Sports", &parent.Id)
	id := func(g *types.SubscribeProxyGroup) string { return strconv.FormatInt(g.Id, 10) }
	reorder := func(parentID *int64, ids ...string) error {
		return logic.SortProxyGroups(&types.SortSubscribeProxyGroupsRequest{ParentId: parentID, Ids: ids})
	}
	require.NoError(t, reorder(nil, id(other), id(parent)))
	require.NoError(t, reorder(&parent.Id, id(sibling), id(child)))
	for _, invalid := range [][]string{{id(child)}, {id(child), id(child)}, {id(child), id(other)}} {
		require.ErrorContains(t, reorder(&parent.Id, invalid...), "each sibling")
	}
	added := create("Music", &parent.Id)
	f.service.Ent.SubscribeApplication.Create().SetName("Group order").SetUserAgent("order-fixture").SetOutputFormat("plain").SetDownloadLink("").
		SetSubscribeTemplate(`{{range proxyGroupsInDisplayOrder}}{{.Name}}|{{end}} / {{range $g := .ProxyGroups}}{{range ruleSetsForGroup $g}}{{.Name}}|{{end}}{{end}}`).SaveX(ctx)
	response, err := NewSubscribeLogic(ctx, f.service, RequestMeta{}).Handler(&types.SubscribeRequest{Token: f.sub.Token, Agent: "order-fixture"})
	require.NoError(t, err)
	require.Equal(t, "Early|Media|Sports|Film|Premieres|Music| / Early|Sports|Premieres|Film|Music|Media|", string(response.Config))
	page, err := logic.ListProxyGroups(&types.GetSubscribeProxyGroupListRequest{Page: 2, Size: 2})
	require.NoError(t, err)
	require.Len(t, page.List, 2)
	require.Equal(t, sibling.Id, page.List[0].Id)
	require.Equal(t, child.Id, page.List[1].Id)
	require.Equal(t, child.Id, *leaf.ParentId)
	require.Greater(t, added.Sort, page.List[1].Sort)
}

func TestAutoAndFinalPinBothOrdersAndProtectType(t *testing.T) {
	f := newDeliveryFixture(t)
	ctx := t.Context()
	db, logic := f.service.Ent, admin.NewResourceLogic(ctx, f.service)
	last := db.SubscribeProxyGroup.Create().SetName("Catch all").SetBuiltinKey("final").SetSort(1).SaveX(ctx)
	middle := db.SubscribeProxyGroup.Create().SetName("Media").SetSort(2).SaveX(ctx)
	proxy := db.SubscribeProxyGroup.Create().SetName("Proxy").SetBuiltinKey("proxy").SetSort(3).SaveX(ctx)
	direct := db.SubscribeProxyGroup.Create().SetName("Direct").SetBuiltinKey("direct").SetSort(4).SaveX(ctx)
	first := db.SubscribeProxyGroup.Create().SetName("Fastest").SetType("url-test").SetBuiltinKey("auto").SetSort(5).SetConfig(`{"hidden":true}`).SaveX(ctx)
	key := func(id int64) string { return strconv.FormatInt(id, 10) }
	for _, ids := range [][]string{
		{key(middle.ID), key(first.ID), key(direct.ID), key(proxy.ID), key(last.ID)},
		{key(first.ID), key(proxy.ID), key(direct.ID), key(middle.ID), key(last.ID)},
		{key(first.ID), key(direct.ID), key(middle.ID), key(proxy.ID), key(last.ID)},
	} {
		require.Error(t, logic.SortProxyGroups(&types.SortSubscribeProxyGroupsRequest{Ids: ids}))
	}
	require.NoError(t, logic.SortProxyGroups(&types.SortSubscribeProxyGroupsRequest{Ids: []string{key(first.ID), key(direct.ID), key(proxy.ID), key(middle.ID), key(last.ID)}}))
	ordered, err := logic.ListProxyGroups(&types.GetSubscribeProxyGroupListRequest{Page: 1, Size: 100})
	require.NoError(t, err)
	require.Equal(t, []int64{first.ID, direct.ID, proxy.ID, middle.ID, last.ID}, []int64{ordered.List[0].Id, ordered.List[1].Id, ordered.List[2].Id, ordered.List[3].Id, ordered.List[4].Id})
	update := types.UpdateSubscribeProxyGroupRequest{Id: first.ID, CreateSubscribeProxyGroupRequest: types.CreateSubscribeProxyGroupRequest{Name: "Renamed Auto", Enabled: true, Type: "select"}}
	_, err = logic.UpdateProxyGroup(&types.UpdateSubscribeProxyGroupRequest{Id: last.ID, CreateSubscribeProxyGroupRequest: types.CreateSubscribeProxyGroupRequest{Name: last.Name, Enabled: true, RuleSetIds: []int64{1}}})
	require.ErrorContains(t, err, "catch-all")
	_, err = logic.UpdateProxyGroup(&update)
	require.ErrorContains(t, err, "url-test")
	update.Type = "url-test"
	update.Config = map[string]any{"hidden": false, "interval": 120, "strategy": "round-robin", "default": "template outlet"}
	changed, err := logic.UpdateProxyGroup(&update)
	require.NoError(t, err)
	require.Equal(t, false, changed.Config["hidden"])
	require.Equal(t, "template outlet", changed.Config["default"])
	require.NotContains(t, changed.Config, "strategy")
	update.Config = map[string]any{"interval": -1}
	_, err = logic.UpdateProxyGroup(&update)
	require.ErrorContains(t, err, "interval")
	resources, err := ResourcesForApplication(ctx, f.service.Store, &client.SubscribeApplication{ProxyGroupIds: []int64{middle.ID}})
	require.NoError(t, err)
	renderer := adapter.Client{Resources: resources, ClientTemplate: `{{range proxyGroupsInDisplayOrder}}{{.Name}}|{{end}} / {{range .ProxyGroups}}{{.Name}}|{{end}} / {{proxyGroupFinal}}`}
	got, err := renderer.Build()
	require.NoError(t, err)
	require.Equal(t, "Renamed Auto|Direct|Proxy|Media|Catch all| / Renamed Auto|Direct|Proxy|Media|Catch all| / Catch all", string(got))
}

func TestBuiltinOutletsStayEnabledAndBindMultipleRuleSets(t *testing.T) {
	fixture := newDeliveryFixture(t)
	store, db, ctx := fixture.service.Store, fixture.service.Ent, t.Context()
	logic := admin.NewResourceLogic(ctx, fixture.service)
	group, err := logic.CreateProxyGroup(&types.CreateSubscribeProxyGroupRequest{Name: "Media", Enabled: true})
	require.NoError(t, err)
	ruleIDs := []int64{
		db.SubscribeRuleSet.Create().SetName("LAN").SetConfig(map[string]interface{}{}).SaveX(ctx).ID,
		db.SubscribeRuleSet.Create().SetName("Office").SetConfig(map[string]interface{}{}).SaveX(ctx).ID,
	}
	for _, key := range []string{"proxy", "direct"} {
		t.Run(key, func(t *testing.T) {
			outlet := db.SubscribeProxyGroup.Create().SetName(key).SetBuiltinKey(key).SetPreference("").SaveX(ctx)
			update := types.UpdateSubscribeProxyGroupRequest{Id: outlet.ID, CreateSubscribeProxyGroupRequest: types.CreateSubscribeProxyGroupRequest{
				Name: "Renamed " + key, Type: "select", RuleSetIds: ruleIDs, Enabled: true,
			}}
			_, err := logic.UpdateProxyGroup(&update)
			require.NoError(t, err)
			update.Enabled = false
			_, err = logic.UpdateProxyGroup(&update)
			require.ErrorContains(t, err, "cannot be disabled")
			update.Enabled, update.ParentId = true, &group.Id
			_, err = logic.UpdateProxyGroup(&update)
			require.ErrorContains(t, err, "cannot have a parent")

			child := types.CreateSubscribeProxyGroupRequest{Name: "Child", ParentId: &outlet.ID, Enabled: true}
			_, err = logic.CreateProxyGroup(&child)
			require.ErrorContains(t, err, "cannot have children")
			_, err = logic.UpdateProxyGroup(&types.UpdateSubscribeProxyGroupRequest{Id: group.Id, CreateSubscribeProxyGroupRequest: child})
			require.ErrorContains(t, err, "cannot have children")
			require.ErrorContains(t, logic.DeleteProxyGroup(&types.DeleteSubscribeProxyGroupRequest{Id: outlet.ID}), "cannot be deleted")

			resources, err := ResourcesForApplication(ctx, store, &client.SubscribeApplication{ProxyGroupIds: []int64{group.Id}, RuleSetIds: ruleIDs[:1]})
			require.NoError(t, err)
			renderer := adapter.Client{Resources: resources, ClientTemplate: `{{with proxyGroupByBuiltin "` + key + `"}}{{if .Enabled}}{{.Name}}{{range ruleSetsForGroup .}}|{{.Name}}{{end}}{{end}}{{end}}`}
			output, err := renderer.Build()
			require.NoError(t, err)
			require.Equal(t, "Renamed "+key+"|LAN|Office", string(output))
		})
	}
}

func TestGroupIDsWithParentsIncludesAncestorsOnce(t *testing.T) {
	rootID := int64(1)
	parentID := int64(2)
	groups := []*subscribeconfig.ProxyGroup{
		{Id: 3, ParentId: &parentID, RuleSetIds: []int64{10, 11}},
		{Id: 2, ParentId: &rootID, RuleSetIds: []int64{11, 12}},
	}
	got := groupIDsWithParents([]int64{3}, groups)
	if want := []int64{3, 2, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("group IDs = %v, want %v", got, want)
	}
}

func TestRuleSetIDsForGroupsIncludesBoundRulesOnce(t *testing.T) {
	groups := []*subscribeconfig.ProxyGroup{
		{RuleSetIds: []int64{10, 11}},
		{RuleSetIds: []int64{11, 12}},
	}
	got := ruleSetIDsForGroups([]int64{10}, groups)
	if want := []int64{10, 11, 12}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rule set IDs = %v, want %v", got, want)
	}
}
