package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type AlyraBinding struct {
	ent.Schema
}

func (AlyraBinding) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "alyra_bindings"}}
}

func (AlyraBinding) Fields() []ent.Field {
	// The transition revision must round-trip through MySQL DATETIME(3).
	revisionTime := func() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
	return []ent.Field{
		field.Int64("id").Immutable(),
		field.Int64("node_id").Unique().Immutable(),
		field.String("api_url").MaxLen(512).NotEmpty(),
		field.String("forward_id").MaxLen(128).NotEmpty(),
		field.String("session_id").MaxLen(128).NotEmpty(),
		field.Bool("target_port_manual").Default(false),
		field.Bool("verify_svc_id").Default(false),
		field.Bool("svc_id_pending").Default(false),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(revisionTime).UpdateDefault(revisionTime),
	}
}

func (AlyraBinding) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("node", Node.Type).Ref("alyra_binding").Field("node_id").Unique().Required().Immutable(),
	}
}

func (AlyraBinding) Indexes() []ent.Index {
	return []ent.Index{index.Fields("api_url", "forward_id").Unique()}
}
