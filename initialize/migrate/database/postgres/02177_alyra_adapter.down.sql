UPDATE "system" AS current
SET "category" = 'nekoproxy',
    "key" = 'NekoproxyConnection',
    "value" = jsonb_build_object(
        'api_url', COALESCE(current."value"::jsonb ->> 'api_url', ''),
        'api_token', COALESCE(current."value"::jsonb ->> 'api_key', '')
    )::text,
    "desc" = 'Nekoproxy API connection'
WHERE current."category" = 'alyra'
  AND current."key" = 'AlyraConnection'
  AND NOT EXISTS (SELECT 1 FROM "system" AS legacy WHERE legacy."key" = 'NekoproxyConnection');

ALTER INDEX "alyrabinding_api_url_forward_id" RENAME TO "nekoproxy_bindings_api_url_forward_id";
ALTER INDEX IF EXISTS "alyra_bindings_node_id_key" RENAME TO "nekoproxy_bindings_node_id_key";
ALTER TABLE "alyra_bindings" RENAME CONSTRAINT "alyra_bindings_nodes_alyra_binding" TO "nekoproxy_bindings_node_fk";
ALTER TABLE "alyra_bindings" RENAME TO "nekoproxy_bindings";
