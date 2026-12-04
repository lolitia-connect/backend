package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// SubscribeProxyGroup stores a reusable proxy-group definition. Config is JSON
// so the same resource can carry Clash and sing-box specific options.
type SubscribeProxyGroup struct {
	ent.Schema
}

func (SubscribeProxyGroup) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "subscribe_proxy_group"}}
}

func (SubscribeProxyGroup) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("parent_id").StorageKey("idx_subscribe_proxy_group_parent_id"),
		index.Fields("builtin_key").StorageKey("idx_subscribe_proxy_group_builtin_key"),
	}
}

func (SubscribeProxyGroup) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").StorageKey("id").Immutable(),
		field.String("name").StorageKey("name").MaxLen(255).Default(""),
		field.String("description").StorageKey("description").Optional(),
		field.String("type").StorageKey("type").Default("select"),
		field.String("config").StorageKey("config").Default("{}"),
		field.JSON("rule_set_ids", []int64{}).StorageKey("rule_set_ids").Optional(),
		field.Int64("parent_id").StorageKey("parent_id").Optional().Nillable(),
		field.Int("sort").Default(0),
		field.String("preference").StorageKey("preference").Default("proxy-first"),
		field.String("builtin_key").StorageKey("builtin_key").Default(""),
		field.Bool("enabled").StorageKey("enabled").Default(true),
		field.Time("created_at").StorageKey("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}
