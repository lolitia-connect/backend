package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

// SubscribeRoute stores a reusable route/rule definition for client templates.
type SubscribeRoute struct {
	ent.Schema
}

func (SubscribeRoute) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "subscribe_route"}}
}

func (SubscribeRoute) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").StorageKey("id").Immutable(),
		field.String("name").StorageKey("name").MaxLen(255).Default(""),
		field.String("description").StorageKey("description").Optional(),
		field.String("type").StorageKey("type").Default("rule"),
		field.String("config").StorageKey("config").Default("{}"),
		field.Bool("enabled").StorageKey("enabled").Default(true),
		field.Time("created_at").StorageKey("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}
