package subscribe

import (
	"context"
	"encoding/json"

	"github.com/perfect-panel/server/adapter"
	"github.com/perfect-panel/server/internal/model/client"
	subscribeconfig "github.com/perfect-panel/server/internal/model/subscribeconfig"
	"github.com/perfect-panel/server/internal/repository"
)

// ResourcesForApplication resolves the rule sets and proxy groups selected by
// a client template. Proxy groups are returned in matching-priority order:
// a deeper child group precedes its parent, allowing the first matching group
// to win while the parent remains the fallback outlet.
func ResourcesForApplication(ctx context.Context, store repository.Store, app *client.SubscribeApplication) (adapter.Resources, error) {
	resources := adapter.Resources{}
	if app == nil {
		return resources, nil
	}
	ruleSetIDs := appendUniqueIDs(nil, app.RuleSetIds...)
	groupIDs := appendUniqueIDs(nil, app.ProxyGroupIds...)
	if len(groupIDs) > 0 {
		allGroups, err := store.SubscribeConfig().ProxyGroups(ctx, nil)
		if err != nil {
			return resources, err
		}
		for _, group := range allGroups {
			if group.BuiltinKey != "" {
				groupIDs = appendUniqueIDs(groupIDs, group.Id)
			}
		}
	}
	groups, err := store.SubscribeConfig().ProxyGroups(ctx, groupIDs)
	if err != nil {
		return resources, err
	}
	if len(groupIDs) > 0 {
		for {
			expandedGroupIDs := groupIDsWithParents(groupIDs, groups)
			if len(expandedGroupIDs) == len(groupIDs) {
				break
			}
			groupIDs = expandedGroupIDs
			groups, err = store.SubscribeConfig().ProxyGroups(ctx, groupIDs)
			if err != nil {
				return resources, err
			}
		}
	}
	if len(ruleSetIDs) > 0 {
		ruleSetIDs = ruleSetIDsForGroups(ruleSetIDs, groups)
	}
	ruleSets, err := store.SubscribeConfig().RuleSets(ctx, ruleSetIDs)
	if err != nil {
		return resources, err
	}
	resources.RuleSets = make([]adapter.RuleSet, 0, len(ruleSets))
	for _, item := range ruleSets {
		resources.RuleSets = append(resources.RuleSets, adapter.RuleSet{Id: item.Id, Name: item.Name, Type: item.Type, URL: item.URL, Rules: item.Rules, Config: item.Config, Behavior: item.Behavior, Format: item.Format, Interval: item.Interval, Enabled: item.Enabled})
	}
	resources.ProxyGroups = make([]adapter.ProxyGroup, 0, len(groups))
	for _, item := range groups {
		resources.ProxyGroups = append(resources.ProxyGroups, adapter.ProxyGroup{Id: item.Id, Name: item.Name, Description: item.Description, Type: item.Type, Config: parseResourceConfig(item.Config), RuleSetIds: item.RuleSetIds, ParentId: item.ParentId, Sort: item.Sort, Preference: item.Preference, BuiltinKey: item.BuiltinKey, Enabled: item.Enabled})
	}
	return resources, nil
}

func groupIDsWithParents(ids []int64, groups []*subscribeconfig.ProxyGroup) []int64 {
	parents := make([]int64, 0, len(groups))
	for _, group := range groups {
		if group.ParentId != nil {
			parents = append(parents, *group.ParentId)
		}
	}
	return appendUniqueIDs(ids, parents...)
}

func ruleSetIDsForGroups(ids []int64, groups []*subscribeconfig.ProxyGroup) []int64 {
	boundIDs := make([]int64, 0)
	for _, group := range groups {
		boundIDs = append(boundIDs, group.RuleSetIds...)
	}
	return appendUniqueIDs(ids, boundIDs...)
}

func appendUniqueIDs(ids []int64, additions ...int64) []int64 {
	seen := make(map[int64]struct{}, len(ids)+len(additions))
	result := make([]int64, 0, len(ids)+len(additions))
	for _, id := range ids {
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	for _, id := range additions {
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}

func parseResourceConfig(value string) map[string]interface{} {
	result := map[string]interface{}{}
	if err := json.Unmarshal([]byte(value), &result); err != nil || result == nil {
		return map[string]interface{}{}
	}
	return result
}
