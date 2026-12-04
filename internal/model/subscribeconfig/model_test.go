package subscribeconfig

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/ent/enttest"
	_ "modernc.org/sqlite"
)

var ruleSetDeleteFixtureID atomic.Uint64

func newRuleSetDeleteClient(t *testing.T) *ent.Client {
	t.Helper()
	database, err := sql.Open("sqlite", fmt.Sprintf("file:subscribe-rule-set-delete-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", ruleSetDeleteFixtureID.Add(1)))
	if err != nil {
		t.Fatal(err)
	}
	client := enttest.NewClient(t, enttest.WithOptions(ent.Driver(entsql.OpenDB(dialect.SQLite, database))))
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestDeleteRuleSetRequiresNoProxyGroupReferences(t *testing.T) {
	ctx := context.Background()
	client := newRuleSetDeleteClient(t)
	store := NewModel(client)
	ruleSet, err := client.SubscribeRuleSet.Create().SetName("Media").SetConfig(map[string]interface{}{}).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	unreferenced, err := client.SubscribeRuleSet.Create().SetName("Unused").SetConfig(map[string]interface{}{}).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Media", "Streaming"} {
		if _, err := client.SubscribeProxyGroup.Create().SetName(name).SetRuleSetIds([]int64{ruleSet.ID}).Save(ctx); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.DeleteRuleSet(ctx, ruleSet.ID); !errors.Is(err, ErrRuleSetReferenced) {
		t.Fatalf("delete referenced rule set error = %v, want ErrRuleSetReferenced", err)
	} else if !strings.Contains(err.Error(), "Media") || !strings.Contains(err.Error(), "Streaming") {
		t.Fatalf("reference error does not identify both groups: %v", err)
	}
	if _, err := client.SubscribeRuleSet.Get(ctx, ruleSet.ID); err != nil {
		t.Fatalf("referenced rule set was removed: %v", err)
	}

	if err := store.DeleteRuleSet(ctx, unreferenced.ID); err != nil {
		t.Fatalf("unreferenced rule set could not be deleted: %v", err)
	}
	groups := client.SubscribeProxyGroup.Query().AllX(ctx)
	for _, group := range groups {
		if err := client.SubscribeProxyGroup.UpdateOneID(group.ID).SetRuleSetIds(nil).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.DeleteRuleSet(ctx, ruleSet.ID); err != nil {
		t.Fatalf("rule set could not be deleted after clearing its group references: %v", err)
	}
}

func TestOrderProxyGroupsPrioritizesChildrenForMatching(t *testing.T) {
	parent := int64(1)
	child := int64(2)
	grandparent := int64(3)
	groups := []*ProxyGroup{
		{Id: 1, Name: "parent"},
		{Id: 2, Name: "child", ParentId: &parent},
		{Id: 3, Name: "grandparent"},
		{Id: 4, Name: "grandchild", ParentId: &grandparent},
		{Id: 5, Name: "great-grandchild", ParentId: &child},
	}
	ordered := orderProxyGroups(groups)
	if ordered[0].Name != "great-grandchild" {
		t.Fatalf("first matching group = %q, want the deepest child", ordered[0].Name)
	}
	positions := map[string]int{}
	for i, group := range ordered {
		positions[group.Name] = i
	}
	if positions["child"] >= positions["parent"] {
		t.Fatalf("child position %d is not before parent position %d", positions["child"], positions["parent"])
	}
	if positions["grandchild"] >= positions["grandparent"] {
		t.Fatalf("grandchild position %d is not before grandparent position %d", positions["grandchild"], positions["grandparent"])
	}
	if positions["great-grandchild"] >= positions["child"] {
		t.Fatalf("great-grandchild position %d is not before child position %d", positions["great-grandchild"], positions["child"])
	}
}

func TestValidateProxyGroupHierarchy(t *testing.T) {
	root := int64(1)
	child := int64(2)
	parents := map[int64]*int64{1: nil, 2: &root, 3: &child}

	if err := validateProxyGroupHierarchy(1, &child, parents); err == nil {
		t.Fatal("expected assigning a descendant as parent to be rejected")
	}
	missing := int64(99)
	if err := validateProxyGroupHierarchy(0, &missing, parents); err == nil {
		t.Fatal("expected missing parent to be rejected")
	}
	if err := validateProxyGroupHierarchy(3, &root, parents); err != nil {
		t.Fatalf("valid parent hierarchy rejected: %v", err)
	}
}
