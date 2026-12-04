package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

// SubscribeRuleSet stores a reusable Clash rule-provider definition.
type SubscribeRuleSet struct {
	ent.Schema
}

func (SubscribeRuleSet) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "subscribe_rule_set"}}
}

func (SubscribeRuleSet) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").StorageKey("id").Immutable(),
		field.String("name").StorageKey("name").MaxLen(255).Default(""),
		field.String("description").StorageKey("description").Optional(),
		field.String("type").StorageKey("type").Default("list"),
		field.String("url").StorageKey("url").Default(""),
		field.JSON("rules", []string{}).StorageKey("rules").Optional(),
		field.JSON("config", map[string]interface{}{}).StorageKey("config"),
		field.String("behavior").StorageKey("behavior").Default(""),
		field.String("format").StorageKey("format").Default(""),
		field.Int("interval").StorageKey("interval").Default(86400),
		field.Bool("enabled").StorageKey("enabled").Default(true),
		field.Time("created_at").StorageKey("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}
