CREATE TABLE IF NOT EXISTS "subscribe_rule_set" (
  "id" BIGSERIAL PRIMARY KEY,
  "name" varchar(255) NOT NULL DEFAULT '',
  "description" varchar(500),
  "type" varchar(32) NOT NULL DEFAULT 'list',
  "url" text NOT NULL DEFAULT '',
  "rules" jsonb,
  "config" jsonb NOT NULL,
  "behavior" varchar(32) NOT NULL DEFAULT '',
  "format" varchar(32) NOT NULL DEFAULT '',
  "interval" integer NOT NULL DEFAULT 86400,
  "enabled" boolean NOT NULL DEFAULT true,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS "subscribe_proxy_group" (
  "id" BIGSERIAL PRIMARY KEY,
  "name" varchar(255) NOT NULL DEFAULT '',
  "description" varchar(500),
  "type" varchar(32) NOT NULL DEFAULT 'select',
  "config" text NOT NULL DEFAULT '{}',
  "rule_set_ids" jsonb,
  "parent_id" bigint,
  "sort" integer NOT NULL DEFAULT 0,
  "preference" varchar(32) NOT NULL DEFAULT 'proxy-first',
  "builtin_key" varchar(32) NOT NULL DEFAULT '',
  "enabled" boolean NOT NULL DEFAULT true,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS "idx_subscribe_proxy_group_parent_id" ON "subscribe_proxy_group" ("parent_id");
CREATE INDEX IF NOT EXISTS "idx_subscribe_proxy_group_builtin_key" ON "subscribe_proxy_group" ("builtin_key");

CREATE TABLE IF NOT EXISTS "subscribe_route" (
  "id" BIGSERIAL PRIMARY KEY,
  "name" varchar(255) NOT NULL DEFAULT '',
  "description" varchar(500),
  "type" varchar(32) NOT NULL DEFAULT 'rule',
  "config" text NOT NULL DEFAULT '{}',
  "enabled" boolean NOT NULL DEFAULT true,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL
);

ALTER TABLE "subscribe_application"
  ADD COLUMN IF NOT EXISTS "rule_set_ids" jsonb,
  ADD COLUMN IF NOT EXISTS "proxy_group_ids" jsonb,
  ADD COLUMN IF NOT EXISTS "route_ids" jsonb;

INSERT INTO "subscribe_proxy_group" ("name", "description", "type", "config", "rule_set_ids", "parent_id", "sort", "preference", "builtin_key", "enabled", "created_at", "updated_at")
SELECT '🚀 Proxy', '系统内置代理出口分组', 'select', '{}', '[]'::jsonb, NULL, 0, '', 'proxy', true, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM "subscribe_proxy_group" WHERE "builtin_key" = 'proxy');
INSERT INTO "subscribe_proxy_group" ("name", "description", "type", "config", "rule_set_ids", "parent_id", "sort", "preference", "builtin_key", "enabled", "created_at", "updated_at")
SELECT '🎯 Direct', '系统内置直连出口分组', 'select', '{}', '[]'::jsonb, NULL, 0, '', 'direct', true, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM "subscribe_proxy_group" WHERE "builtin_key" = 'direct');

UPDATE subscribe_proxy_group AS child
SET parent_id = NULL,
    preference = CASE outlet.builtin_key WHEN 'direct' THEN 'direct-first' ELSE 'proxy-first' END
FROM subscribe_proxy_group AS outlet
WHERE child.parent_id = outlet.id AND outlet.builtin_key IN ('proxy', 'direct') AND child.builtin_key = '';
UPDATE subscribe_proxy_group
SET enabled = TRUE, parent_id = NULL, preference = ''
WHERE builtin_key IN ('proxy', 'direct');

WITH candidate AS (
  SELECT id FROM subscribe_proxy_group
  WHERE builtin_key='' AND
    (name IN ('🌏 Auto','Auto') OR (type IN ('url-test','urltest') AND config::jsonb @> '{"nodes_only":true}'))
    AND NOT EXISTS (SELECT 1 FROM subscribe_proxy_group WHERE builtin_key='auto')
  ORDER BY (config::jsonb @> '{"nodes_only":true}') DESC, id LIMIT 1
)
UPDATE subscribe_proxy_group g SET builtin_key='auto', type='url-test', parent_id=NULL, preference='', enabled=TRUE,
  config=(g.config::jsonb || '{"hidden":true}'::jsonb)::text
FROM candidate WHERE g.id=candidate.id;

WITH candidate AS (
  SELECT id FROM subscribe_proxy_group
  WHERE builtin_key='' AND (name IN ('🐠 Final','Final') OR config::jsonb @> '{"fallback":true}')
    AND NOT EXISTS (SELECT 1 FROM subscribe_proxy_group WHERE builtin_key='final')
  ORDER BY (config::jsonb @> '{"fallback":true}') DESC, id LIMIT 1
)
UPDATE subscribe_proxy_group g SET builtin_key='final', parent_id=NULL, preference='', enabled=TRUE
FROM candidate WHERE g.id=candidate.id;

INSERT INTO subscribe_proxy_group (name,type,config,rule_set_ids,parent_id,sort,preference,builtin_key,enabled,created_at,updated_at)
SELECT '🌏 Auto','url-test','{"hidden":true}','[]'::jsonb,NULL,0,'','auto',TRUE,NOW(),NOW()
WHERE NOT EXISTS (SELECT 1 FROM subscribe_proxy_group WHERE builtin_key='auto');
INSERT INTO subscribe_proxy_group (name,type,config,rule_set_ids,parent_id,sort,preference,builtin_key,enabled,created_at,updated_at)
SELECT '🐠 Final','select','{}','[]'::jsonb,NULL,0,'','final',TRUE,NOW(),NOW()
WHERE NOT EXISTS (SELECT 1 FROM subscribe_proxy_group WHERE builtin_key='final');

UPDATE subscribe_proxy_group AS child SET parent_id=NULL
FROM subscribe_proxy_group AS parent
WHERE child.parent_id=parent.id AND parent.builtin_key IN ('auto','final');

UPDATE subscribe_proxy_group
SET name = CASE builtin_key
  WHEN 'auto' THEN CASE WHEN name IN ('🌏 Auto', 'Auto') THEN '🌏 Auto' ELSE name END
  WHEN 'direct' THEN CASE WHEN name IN ('🎯 Direct', 'Direct', '直连') THEN '🎯 Direct' ELSE name END
  WHEN 'proxy' THEN CASE WHEN name IN ('🚀 Proxy', 'Proxy', '代理') THEN '🚀 Proxy' ELSE name END
  WHEN 'final' THEN CASE WHEN name IN ('🐠 Final', 'Final') THEN '🐠 Final' ELSE name END
END
WHERE builtin_key IN ('auto','direct','proxy','final');

WITH ranks AS (
  SELECT id, ROW_NUMBER() OVER (
    PARTITION BY parent_id
    ORDER BY CASE builtin_key WHEN 'auto' THEN 0 WHEN 'direct' THEN 1 WHEN 'proxy' THEN 2 WHEN 'final' THEN 4 ELSE 3 END,
      COALESCE(substring(config FROM '"display_order"\s*:\s*([0-9]+)\s*[,}]')::numeric, id), id
  ) AS position
  FROM subscribe_proxy_group
)
UPDATE subscribe_proxy_group AS g SET sort = ranks.position FROM ranks WHERE ranks.id = g.id;
