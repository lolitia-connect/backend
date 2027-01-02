package server

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/ent/usersubscribe"
	"github.com/perfect-panel/server/internal/model/group"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/model/subscribe"
	"github.com/perfect-panel/server/internal/model/user"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/tool"
)

type alyraGrantKey struct {
	planID, primary int64
	expired         bool
}

type alyraGrants struct {
	listener *alyraListener
	public   bool
	grace    *group.NodeGroup
	plans    map[int64]*subscribe.Subscribe
	access   map[alyraGrantKey]*types.AlyraAccess
}

// A user's primary assignment replaces only the plan primary. Backup groups
// remain eligible. A legacy ID/tag match must not spill onto a grouped line.
func planAllowsNode(plan *subscribe.Subscribe, primary int64, public bool, n *ent.Node) bool {
	if len(n.NodeGroupIds) > 0 {
		for _, id := range n.NodeGroupIds {
			if id > 0 && (id == primary || slices.Contains(plan.NodeGroupIds, id)) {
				return true
			}
		}
		return false
	}
	if public {
		return !n.IsHidden
	}
	if csvContains(plan.Nodes, strconv.FormatInt(n.ID, 10)) {
		return true
	}
	for tag := range strings.SplitSeq(n.Tags, ",") {
		if tag != "" && csvContains(plan.NodeTags, tag) {
			return true
		}
	}
	return false
}

func csvContains(values, want string) bool {
	for value := range strings.SplitSeq(values, ",") {
		if value == want {
			return true
		}
	}
	return false
}

func (g *alyraGrants) forPlan(plan *subscribe.Subscribe, primary int64, expired bool) *types.AlyraAccess {
	key := alyraGrantKey{primary: primary, expired: expired}
	if plan != nil {
		key.planID = plan.Id
	}
	if access, ok := g.access[key]; ok {
		return access
	}
	access := &types.AlyraAccess{ServiceIDs: []string{}, Revision: g.listener.ingress.Revision}
	for _, route := range g.listener.routes {
		if expired && (g.grace == nil || !slices.Contains(route.node.NodeGroupIds, g.grace.Id)) {
			continue
		}
		if plan != nil && !planAllowsNode(plan, primary, g.public, route.node) {
			continue
		}
		if route.serviceID == "" {
			access.AllowPlain = true
		} else {
			access.ServiceIDs = append(access.ServiceIDs, route.serviceID)
		}
	}
	if len(access.ServiceIDs) == 0 && !access.AllowPlain {
		access = nil
	} else {
		slices.Sort(access.ServiceIDs)
	}
	g.access[key] = access
	return access
}

func (l *GetServerUserListLogic) alyraCandidates(listener *alyraListener, now time.Time) (*alyraGrants, []int64, error) {
	store := l.svcCtx.Store
	grants := &alyraGrants{listener: listener, plans: make(map[int64]*subscribe.Subscribe), access: make(map[alyraGrantKey]*types.AlyraAccess)}
	setting, err := store.System().FindByCategoryKey(l.ctx, "group", "enabled")
	if err != nil && !ent.IsNotFound(err) {
		return nil, nil, err
	}
	grants.public = setting != nil && (setting.Value == "true" || setting.Value == "1")
	var groups []int64
	for _, route := range listener.routes {
		for _, id := range route.node.NodeGroupIds {
			if id > 0 {
				groups = append(groups, id)
			}
		}
	}
	if len(groups) > 0 {
		grace, err := store.Group().FindExpiredNodeGroup(l.ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, nil, err
		}
		if grace != nil && slices.Contains(groups, grace.Id) {
			grants.grace = grace
		}
	}
	plans, err := store.Subscribe().QueryAll(l.ctx)
	if err != nil {
		return nil, nil, err
	}
	var planIDs []int64
	for _, plan := range plans {
		grants.plans[plan.Id] = plan
		if grants.forPlan(plan, plan.NodeGroupId, false) != nil {
			planIDs = append(planIDs, plan.Id)
		}
	}
	// Include primary overrides even when their original plan doesn't match
	// this listener. This is a candidate filter, never an authorization grant.
	eligible := usersubscribe.And(usersubscribe.StatusIn(0, 1), usersubscribe.Or(
		usersubscribe.SubscribeIDIn(planIDs...), usersubscribe.NodeGroupIDIn(tool.RemoveDuplicateElements(groups...)...),
	))
	if grants.grace != nil {
		eligible = usersubscribe.Or(eligible, user.ExpiredSubscriptionCandidates(grants.grace.GraceCutoff(now), now))
	}
	ids, err := store.Ent().UserSubscribe.Query().Where(eligible).Order(usersubscribe.ByID()).IDs(l.ctx)
	return grants, ids, err
}

func (l *GetServerUserListLogic) alyraUser(grants *alyraGrants, sub *user.Subscribe, now time.Time) types.ServerUser {
	entry := types.ServerUser{Id: sub.Id, UUID: sub.UUID}
	if user.HasSubscriptionExpired(sub.ExpireTime, now) {
		if grants.grace != nil && grants.grace.AllowsGraceAccess(sub.ExpireTime, sub.ExpiredUpload, sub.ExpiredDownload, now) {
			entry.SpeedLimit = l.graceSpeedLimit(grants.grace.SpeedLimit, grants.plans[sub.SubscribeId], sub.UserId, sub.Id)
			entry.AlyraAccess = grants.forPlan(nil, 0, true)
		}
		return entry
	}
	plan := grants.plans[sub.SubscribeId]
	if plan == nil || sub.Status > 1 || (sub.Traffic > 0 && sub.Upload+sub.Download >= sub.Traffic) {
		return entry
	}
	primary := sub.NodeGroupId
	if primary == 0 {
		primary = plan.NodeGroupId
	}
	entry.AlyraAccess = grants.forPlan(plan, primary, false)
	if entry.AlyraAccess != nil {
		entry.SpeedLimit = l.calculateEffectiveSpeedLimit(plan, sub.UserId, sub.Id)
		entry.DeviceLimit = plan.DeviceLimit
	}
	return entry
}

func (l *GetServerUserListLogic) alyraUserList(req *types.GetServerUserListRequest, listener *alyraListener) (*types.GetServerUserListResponse, error) {
	server, err := l.svcCtx.Store.Node().FindOneServer(l.ctx, req.ServerId)
	if err != nil {
		return nil, err
	}
	protocols, err := server.UnmarshalProtocols()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(protocols, func(p node.Protocol) bool {
		return p.Enable && p.Type == req.Protocol && p.Id == req.ProtocolId
	}) {
		return nil, fmt.Errorf("enabled protocol instance %s:%s not found", req.Protocol, req.ProtocolId)
	}
	now := time.Now()
	grants, ids, err := l.alyraCandidates(listener, now)
	if err != nil {
		return nil, err
	}
	users := make([]types.ServerUser, 0, len(ids))
	credentials := make(map[string]struct{}, len(ids))
	for offset := 0; offset < len(ids); offset += 500 {
		batch := ids[offset:min(offset+500, len(ids))]
		subs, err := l.enabledSubscriptions(batch)
		if err != nil {
			return nil, err
		}
		for _, id := range batch {
			sub := subs[id]
			if sub == nil || sub.UUID == "" {
				continue
			}
			entry := l.alyraUser(grants, sub, now)
			if entry.AlyraAccess == nil {
				continue
			}
			entry.UUID, err = node.ProtocolCredential(req.Protocol, entry.UUID)
			if err != nil {
				return nil, err
			}
			if _, exists := credentials[entry.UUID]; exists {
				return nil, fmt.Errorf("ambiguous subscription credential on listener %s:%s", req.Protocol, req.ProtocolId)
			}
			credentials[entry.UUID] = struct{}{}
			users = append(users, entry)
		}
	}
	revision, err := AlyraPolicyRevision(l.ctx, l.svcCtx, req.ServerId, req.Protocol, req.ProtocolId)
	if err != nil {
		return nil, err
	}
	if revision != listener.ingress.Revision {
		return nil, node.ErrServerBusy
	}
	return &types.GetServerUserListResponse{Users: users}, nil
}
