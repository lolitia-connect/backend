ALTER TABLE "subscribe_application"
  DROP COLUMN IF EXISTS "rule_set_ids",
  DROP COLUMN IF EXISTS "proxy_group_ids",
  DROP COLUMN IF EXISTS "route_ids";
DROP TABLE IF EXISTS "subscribe_route";
DROP TABLE IF EXISTS "subscribe_proxy_group";
DROP TABLE IF EXISTS "subscribe_rule_set";
