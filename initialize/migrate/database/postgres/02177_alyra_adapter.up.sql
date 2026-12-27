ALTER TABLE IF EXISTS "nekoproxy_bindings" RENAME TO "alyra_bindings";
ALTER INDEX IF EXISTS "nekoproxy_bindings_node_id_key" RENAME TO "alyra_bindings_node_id_key";
ALTER INDEX IF EXISTS "nekoproxy_bindings_api_url_forward_id" RENAME TO "alyrabinding_api_url_forward_id";
ALTER TABLE "alyra_bindings" RENAME CONSTRAINT "nekoproxy_bindings_node_fk" TO "alyra_bindings_nodes_alyra_binding";

UPDATE "system" AS current
SET "category" = 'alyra',
    "key" = 'AlyraConnection',
    "value" = jsonb_build_object(
        'api_url', COALESCE(current."value"::jsonb ->> 'api_url', ''),
        'api_key', COALESCE(current."value"::jsonb ->> 'api_key', current."value"::jsonb ->> 'api_token', '')
    )::text,
    "desc" = 'Alyra API connection'
WHERE current."category" = 'nekoproxy'
  AND current."key" = 'NekoproxyConnection'
  AND NOT EXISTS (SELECT 1 FROM "system" AS legacy WHERE legacy."key" = 'AlyraConnection');
