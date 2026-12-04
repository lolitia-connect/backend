package subscribeconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/ent/predicate"
	entproxygroup "github.com/perfect-panel/server/ent/subscribeproxygroup"
	entroutes "github.com/perfect-panel/server/ent/subscriberoute"
	entruleset "github.com/perfect-panel/server/ent/subscriberuleset"
	"github.com/perfect-panel/server/pkg/grouptree"
	"github.com/perfect-panel/server/pkg/proxygroup"
)

var (
	ErrBuiltinProxyGroup   = errors.New("built-in proxy group")
	ErrProxyGroupOrder     = errors.New("provide each sibling group exactly once in the new order")
	ErrMixedRuleSetSources = errors.New("choose either a remote URL or local rules for this rule set")
	ErrRuleSetReferenced   = errors.New("rule set is referenced by proxy groups")
)

type RuleSet struct {
	Id                                             int64
	Name, Description, Type, URL, Behavior, Format string
	Rules                                          []string
	Config                                         map[string]interface{}
	Interval                                       int
	Enabled                                        bool
	CreatedAt, UpdatedAt                           time.Time
}
type ProxyGroup struct {
	Id                              int64
	Name, Description, Type, Config string
	RuleSetIds                      []int64
	ParentId                        *int64
	Sort                            int
	Preference, BuiltinKey          string
	Enabled                         bool
	CreatedAt, UpdatedAt            time.Time
}
type Route struct {
	Id                              int64
	Name, Description, Type, Config string
	Enabled                         bool
	CreatedAt, UpdatedAt            time.Time
}

type Model interface {
	RuleSets(context.Context, []int64) ([]*RuleSet, error)
	CreateRuleSet(context.Context, *RuleSet) error
	UpdateRuleSet(context.Context, *RuleSet) error
	DeleteRuleSet(context.Context, int64) error
	ListRuleSets(context.Context, int, int) (int64, []*RuleSet, error)
	ProxyGroups(context.Context, []int64) ([]*ProxyGroup, error)
	CreateProxyGroup(context.Context, *ProxyGroup) error
	UpdateProxyGroup(context.Context, *ProxyGroup) error
	DeleteProxyGroup(context.Context, int64) error
	SortProxyGroups(context.Context, *int64, []int64) error
	ListProxyGroups(context.Context, int, int) (int64, []*ProxyGroup, error)
	Routes(context.Context, []int64) ([]*Route, error)
	CreateRoute(context.Context, *Route) error
	UpdateRoute(context.Context, *Route) error
	DeleteRoute(context.Context, int64) error
	ListRoutes(context.Context, int, int) (int64, []*Route, error)
}
type model struct{ db *ent.Client }

func NewModel(db *ent.Client) Model { return &model{db: db} }
func normalizePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 100
	}
	if size > 1000 {
		size = 1000
	}
	return page, size
}
func (m *model) RuleSets(ctx context.Context, ids []int64) ([]*RuleSet, error) {
	q := m.db.SubscribeRuleSet.Query()
	if len(ids) > 0 {
		q = q.Where(entruleset.IDIn(ids...))
	}
	items, err := q.Order(entruleset.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	r := make([]*RuleSet, 0, len(items))
	for _, x := range items {
		r = append(r, ruleSetFromEnt(x))
	}
	return r, nil
}
func prepareRuleSet(d *RuleSet) error {
	d.URL = strings.TrimSpace(d.URL)
	rules := make([]string, 0, len(d.Rules))
	for _, line := range d.Rules {
		if rule := strings.TrimSpace(line); rule != "" {
			rules = append(rules, rule)
		}
	}
	if d.URL != "" && len(rules) > 0 {
		return ErrMixedRuleSetSources
	}
	d.Rules = rules
	if d.Type == "" {
		d.Type = "list"
	}
	if d.Behavior == "" {
		d.Behavior = "classical"
	}
	if d.URL == "" {
		d.Format, d.Interval = "", 0
	}
	if d.Config == nil {
		d.Config = map[string]interface{}{}
	}
	return nil
}

func (m *model) CreateRuleSet(ctx context.Context, d *RuleSet) error {
	if err := prepareRuleSet(d); err != nil {
		return err
	}
	if d.URL != "" {
		if d.Format == "" {
			d.Format = "text"
		}
		if d.Interval <= 0 {
			d.Interval = 86400
		}
	}
	x, err := m.db.SubscribeRuleSet.Create().SetName(d.Name).SetNillableDescription(&d.Description).SetType(d.Type).SetURL(d.URL).SetRules(d.Rules).SetConfig(d.Config).SetBehavior(d.Behavior).SetFormat(d.Format).SetInterval(d.Interval).SetEnabled(d.Enabled).Save(ctx)
	if err != nil {
		return err
	}
	*d = *ruleSetFromEnt(x)
	return nil
}
func (m *model) UpdateRuleSet(ctx context.Context, d *RuleSet) error {
	if err := prepareRuleSet(d); err != nil {
		return err
	}
	u := m.db.SubscribeRuleSet.UpdateOneID(d.Id).SetName(d.Name).SetType(d.Type).SetURL(d.URL).SetRules(d.Rules).SetConfig(d.Config).SetBehavior(d.Behavior).SetFormat(d.Format).SetInterval(d.Interval).SetEnabled(d.Enabled)
	if d.Description == "" {
		u.ClearDescription()
	} else {
		u.SetDescription(d.Description)
	}
	x, err := u.Save(ctx)
	if err != nil {
		return err
	}
	*d = *ruleSetFromEnt(x)
	return nil
}
func (m *model) DeleteRuleSet(ctx context.Context, id int64) error {
	groups, err := m.ProxyGroups(ctx, nil)
	if err != nil {
		return err
	}
	groupNames := make([]string, 0)
	for _, group := range groups {
		if slices.Contains(group.RuleSetIds, id) {
			groupNames = append(groupNames, group.Name)
		}
	}
	if len(groupNames) > 0 {
		return fmt.Errorf("%w: %s", ErrRuleSetReferenced, strings.Join(groupNames, ", "))
	}
	return m.db.SubscribeRuleSet.DeleteOneID(id).Exec(ctx)
}
func (m *model) ListRuleSets(ctx context.Context, page, size int) (int64, []*RuleSet, error) {
	page, size = normalizePage(page, size)
	q := m.db.SubscribeRuleSet.Query()
	n, err := q.Clone().Count(ctx)
	if err != nil {
		return 0, nil, err
	}
	items, err := q.Order(entruleset.ByID()).Offset((page - 1) * size).Limit(size).All(ctx)
	if err != nil {
		return 0, nil, err
	}
	r := make([]*RuleSet, 0, len(items))
	for _, x := range items {
		r = append(r, ruleSetFromEnt(x))
	}
	return int64(n), r, nil
}
func (m *model) ProxyGroups(ctx context.Context, ids []int64) ([]*ProxyGroup, error) {
	q := m.db.SubscribeProxyGroup.Query()
	if len(ids) > 0 {
		q = q.Where(entproxygroup.IDIn(ids...))
	}
	items, err := q.Order(entproxygroup.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	return orderProxyGroups(proxyGroupsFromEnt(items)), nil
}
func validateProxyGroupHierarchy(id int64, parentID *int64, parents map[int64]*int64) error {
	if parentID == nil {
		return nil
	}
	if id != 0 && *parentID == id {
		return errors.New("proxy group cannot be its own parent")
	}
	if _, ok := parents[*parentID]; !ok {
		return errors.New("proxy group parent does not exist")
	}
	current := *parentID
	seen := map[int64]bool{}
	for {
		if seen[current] {
			return errors.New("proxy group parent hierarchy contains a cycle")
		}
		seen[current] = true
		if id != 0 && current == id {
			return errors.New("proxy group parent hierarchy contains a cycle")
		}
		parent, ok := parents[current]
		if !ok || parent == nil {
			return nil
		}
		current = *parent
	}
}

func (m *model) validateProxyGroupParent(ctx context.Context, id int64, parentID *int64) error {
	if parentID == nil {
		return nil
	}
	items, err := m.db.SubscribeProxyGroup.Query().Select(entproxygroup.FieldID, entproxygroup.FieldParentID, entproxygroup.FieldBuiltinKey).All(ctx)
	if err != nil {
		return err
	}
	parents := make(map[int64]*int64, len(items))
	for _, item := range items {
		if item.ID == *parentID && item.BuiltinKey != "" {
			return fmt.Errorf("%w cannot have children", ErrBuiltinProxyGroup)
		}
		parents[item.ID] = item.ParentID
	}
	return validateProxyGroupHierarchy(id, parentID, parents)
}

func siblings(parent *int64) predicate.SubscribeProxyGroup {
	if parent == nil {
		return entproxygroup.ParentIDIsNil()
	}
	return entproxygroup.ParentIDEQ(*parent)
}

func (m *model) nextGroupSort(ctx context.Context, parent *int64) (int, error) {
	last, err := m.db.SubscribeProxyGroup.Query().Where(siblings(parent)).Order(ent.Desc(entproxygroup.FieldSort)).First(ctx)
	if ent.IsNotFound(err) {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	return last.Sort + 1, nil
}

func (m *model) SortProxyGroups(ctx context.Context, parent *int64, ids []int64) error {
	if len(ids) == 0 {
		return ErrProxyGroupOrder
	}
	tx, err := m.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.SubscribeProxyGroup.Query().Where(siblings(parent), func(s *entsql.Selector) {
		if s.Dialect() != dialect.SQLite {
			s.ForUpdate()
		}
	}).Order(entproxygroup.ByID()).All(ctx)
	if err != nil {
		return err
	}
	if len(rows) != len(ids) {
		return ErrProxyGroupOrder
	}
	positions := make(map[int64]int, len(ids))
	for i, id := range ids {
		positions[id] = i + 1
	}
	for _, row := range rows {
		position, ok := positions[row.ID]
		pinned := false
		switch row.BuiltinKey {
		case "auto":
			pinned = position == 1
		case "direct":
			pinned = position == 2
		case "proxy":
			pinned = position == 3
		case "final":
			pinned = position == len(ids)
		default:
			pinned = true
		}
		if !ok || !pinned {
			return ErrProxyGroupOrder
		}
		if row.Sort != position {
			if err := tx.SubscribeProxyGroup.UpdateOneID(row.ID).SetSort(position).Exec(ctx); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func prepareProxyGroup(d *ProxyGroup, existing *ent.SubscribeProxyGroup) error {
	oldType, builtin := "", ""
	if existing != nil {
		oldType, builtin = existing.Type, existing.BuiltinKey
		if d.Type == "" {
			d.Type = oldType
		}
	}
	d.Type = proxygroup.CanonicalType(d.Type)
	if builtin == "auto" && d.Type != "url-test" {
		return fmt.Errorf("%w Auto must use url-test", ErrBuiltinProxyGroup)
	}
	if !proxygroup.Supported(d.Type) && d.Type != oldType {
		return fmt.Errorf("%w: unknown type %q", proxygroup.ErrOptions, d.Type)
	}
	options := make(map[string]any)
	if d.Config != "" {
		if err := json.Unmarshal([]byte(d.Config), &options); err != nil || options == nil {
			return fmt.Errorf("%w: expected an object", proxygroup.ErrOptions)
		}
	}
	if builtin == "auto" {
		if _, ok := options["hidden"]; !ok {
			var previous struct {
				Hidden *bool `json:"hidden"`
			}
			_ = json.Unmarshal([]byte(existing.Config), &previous)
			options["hidden"] = previous.Hidden == nil || *previous.Hidden
		}
	}
	if err := proxygroup.CleanOptions(d.Type, options); err != nil {
		return err
	}
	encoded, err := json.Marshal(options)
	if err == nil {
		d.Config = string(encoded)
	}
	return err
}

func (m *model) CreateProxyGroup(ctx context.Context, d *ProxyGroup) error {
	if d.BuiltinKey != "" {
		return fmt.Errorf("%w is reserved for system outlets", ErrBuiltinProxyGroup)
	}
	if err := prepareProxyGroup(d, nil); err != nil {
		return err
	}
	if err := m.validateProxyGroupParent(ctx, 0, d.ParentId); err != nil {
		return err
	}
	position, err := m.nextGroupSort(ctx, d.ParentId)
	if err != nil {
		return err
	}
	x, err := m.db.SubscribeProxyGroup.Create().SetSort(position).SetName(d.Name).SetNillableDescription(&d.Description).SetType(d.Type).SetConfig(d.Config).SetRuleSetIds(d.RuleSetIds).SetNillableParentID(d.ParentId).SetPreference(d.Preference).SetBuiltinKey(d.BuiltinKey).SetEnabled(d.Enabled).Save(ctx)
	if err != nil {
		return err
	}
	*d = *proxyGroupFromEnt(x)
	return nil
}
func (m *model) UpdateProxyGroup(ctx context.Context, d *ProxyGroup) error {
	existing, err := m.db.SubscribeProxyGroup.Get(ctx, d.Id)
	if err != nil {
		return err
	}
	if d.BuiltinKey != "" && d.BuiltinKey != existing.BuiltinKey {
		return fmt.Errorf("%w identity cannot be changed", ErrBuiltinProxyGroup)
	}
	if existing.BuiltinKey != "" {
		if !d.Enabled {
			return fmt.Errorf("%w cannot be disabled", ErrBuiltinProxyGroup)
		}
		if d.ParentId != nil {
			return fmt.Errorf("%w cannot have a parent", ErrBuiltinProxyGroup)
		}
		if existing.BuiltinKey == "final" && len(d.RuleSetIds) > 0 && !slices.Equal(d.RuleSetIds, existing.RuleSetIds) {
			return fmt.Errorf("%w Final is the catch-all", ErrBuiltinProxyGroup)
		}
		d.Preference = ""
	}
	if err := prepareProxyGroup(d, existing); err != nil {
		return err
	}
	if err := m.validateProxyGroupParent(ctx, d.Id, d.ParentId); err != nil {
		return err
	}
	u := m.db.SubscribeProxyGroup.UpdateOneID(d.Id).SetName(d.Name).SetType(d.Type).SetConfig(d.Config).SetRuleSetIds(d.RuleSetIds).SetPreference(d.Preference).SetEnabled(d.Enabled)
	moved := (d.ParentId == nil) != (existing.ParentID == nil) || (d.ParentId != nil && existing.ParentID != nil && *d.ParentId != *existing.ParentID)
	if moved {
		position, err := m.nextGroupSort(ctx, d.ParentId)
		if err != nil {
			return err
		}
		u.SetSort(position)
	}
	if d.Description == "" {
		u.ClearDescription()
	} else {
		u.SetDescription(d.Description)
	}
	if d.ParentId == nil {
		u.ClearParentID()
	} else {
		u.SetParentID(*d.ParentId)
	}
	x, err := u.Save(ctx)
	if err != nil {
		return err
	}
	*d = *proxyGroupFromEnt(x)
	return nil
}
func (m *model) DeleteProxyGroup(ctx context.Context, id int64) error {
	group, err := m.db.SubscribeProxyGroup.Get(ctx, id)
	if err != nil {
		return err
	}
	if group.BuiltinKey != "" {
		return fmt.Errorf("%w cannot be deleted", ErrBuiltinProxyGroup)
	}
	children, err := m.db.SubscribeProxyGroup.Query().Where(entproxygroup.ParentID(id)).Count(ctx)
	if err != nil {
		return err
	}
	if children > 0 {
		return errors.New("proxy group with child groups cannot be deleted")
	}
	return m.db.SubscribeProxyGroup.DeleteOneID(id).Exec(ctx)
}
func (m *model) ListProxyGroups(ctx context.Context, page, size int) (int64, []*ProxyGroup, error) {
	page, size = normalizePage(page, size)
	items, err := m.db.SubscribeProxyGroup.Query().All(ctx)
	if err != nil {
		return 0, nil, err
	}
	ordered := grouptree.Order(proxyGroupsFromEnt(items), groupKey, false)
	if len(ordered) == 0 || page > (len(ordered)-1)/size+1 {
		return int64(len(ordered)), []*ProxyGroup{}, nil
	}
	start := (page - 1) * size
	return int64(len(ordered)), ordered[start:min(start+size, len(ordered))], nil
}
func (m *model) Routes(ctx context.Context, ids []int64) ([]*Route, error) {
	q := m.db.SubscribeRoute.Query()
	if len(ids) > 0 {
		q = q.Where(entroutes.IDIn(ids...))
	}
	items, err := q.Order(entroutes.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	r := make([]*Route, 0, len(items))
	for _, x := range items {
		r = append(r, routeFromEnt(x))
	}
	return r, nil
}
func (m *model) CreateRoute(ctx context.Context, d *Route) error {
	if d.Config == "" {
		d.Config = "{}"
	}
	if !json.Valid([]byte(d.Config)) {
		return errors.New("route config must be valid JSON")
	}
	x, err := m.db.SubscribeRoute.Create().SetName(d.Name).SetNillableDescription(&d.Description).SetType(d.Type).SetConfig(d.Config).SetEnabled(d.Enabled).Save(ctx)
	if err != nil {
		return err
	}
	*d = *routeFromEnt(x)
	return nil
}
func (m *model) UpdateRoute(ctx context.Context, d *Route) error {
	if d.Config == "" {
		d.Config = "{}"
	}
	if !json.Valid([]byte(d.Config)) {
		return errors.New("route config must be valid JSON")
	}
	u := m.db.SubscribeRoute.UpdateOneID(d.Id).SetName(d.Name).SetType(d.Type).SetConfig(d.Config).SetEnabled(d.Enabled)
	if d.Description == "" {
		u.ClearDescription()
	} else {
		u.SetDescription(d.Description)
	}
	x, err := u.Save(ctx)
	if err != nil {
		return err
	}
	*d = *routeFromEnt(x)
	return nil
}
func (m *model) DeleteRoute(ctx context.Context, id int64) error {
	return m.db.SubscribeRoute.DeleteOneID(id).Exec(ctx)
}
func (m *model) ListRoutes(ctx context.Context, page, size int) (int64, []*Route, error) {
	page, size = normalizePage(page, size)
	q := m.db.SubscribeRoute.Query()
	n, err := q.Clone().Count(ctx)
	if err != nil {
		return 0, nil, err
	}
	items, err := q.Order(entroutes.ByID()).Offset((page - 1) * size).Limit(size).All(ctx)
	if err != nil {
		return 0, nil, err
	}
	r := make([]*Route, 0, len(items))
	for _, x := range items {
		r = append(r, routeFromEnt(x))
	}
	return int64(n), r, nil
}
func ruleSetFromEnt(x *ent.SubscribeRuleSet) *RuleSet {
	d := &RuleSet{Id: x.ID, Name: x.Name, Description: x.Description, Type: x.Type, URL: strings.TrimSpace(x.URL), Rules: x.Rules, Config: x.Config, Behavior: x.Behavior, Format: x.Format, Interval: x.Interval, Enabled: x.Enabled, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt}
	if d.URL != "" {
		// Older rows could contain both sources. Their URL was the active provider.
		d.Rules = nil
	} else {
		d.Format, d.Interval = "", 0
	}
	return d
}
func proxyGroupFromEnt(x *ent.SubscribeProxyGroup) *ProxyGroup {
	return &ProxyGroup{Id: x.ID, Name: x.Name, Description: x.Description, Type: x.Type, Config: x.Config, RuleSetIds: x.RuleSetIds, ParentId: x.ParentID, Sort: x.Sort, Preference: x.Preference, BuiltinKey: x.BuiltinKey, Enabled: x.Enabled, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt}
}
func routeFromEnt(x *ent.SubscribeRoute) *Route {
	return &Route{Id: x.ID, Name: x.Name, Description: x.Description, Type: x.Type, Config: x.Config, Enabled: x.Enabled, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt}
}
func proxyGroupsFromEnt(xs []*ent.SubscribeProxyGroup) []*ProxyGroup {
	r := make([]*ProxyGroup, 0, len(xs))
	for _, x := range xs {
		r = append(r, proxyGroupFromEnt(x))
	}
	return r
}
func groupKey(g *ProxyGroup) (int64, *int64, int) {
	return g.Id, g.ParentId, grouptree.Position(g.BuiltinKey, g.Sort)
}

func orderProxyGroups(items []*ProxyGroup) []*ProxyGroup {
	return grouptree.Order(items, groupKey, true)
}
