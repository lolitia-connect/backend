RENAME TABLE `nekoproxy_bindings` TO `alyra_bindings`;

ALTER TABLE `alyra_bindings` RENAME INDEX `nekoproxy_bindings_node_id` TO `alyra_bindings_node_id`;
ALTER TABLE `alyra_bindings` RENAME INDEX `nekoproxy_bindings_api_url_forward_id` TO `alyrabinding_api_url_forward_id`;
ALTER TABLE `alyra_bindings` DROP FOREIGN KEY `nekoproxy_bindings_node_fk`;
ALTER TABLE `alyra_bindings`
    ADD CONSTRAINT `alyra_bindings_nodes_alyra_binding` FOREIGN KEY (`node_id`) REFERENCES `nodes` (`id`) ON DELETE CASCADE;

UPDATE `system` AS current
LEFT JOIN `system` AS legacy ON legacy.`key` = 'AlyraConnection'
SET current.`category` = 'alyra',
    current.`key` = 'AlyraConnection',
    current.`value` = JSON_OBJECT(
        'api_url', JSON_UNQUOTE(JSON_EXTRACT(current.`value`, '$.api_url')),
        'api_key', COALESCE(
            JSON_UNQUOTE(JSON_EXTRACT(current.`value`, '$.api_key')),
            JSON_UNQUOTE(JSON_EXTRACT(current.`value`, '$.api_token'))
        )
    ),
    current.`desc` = 'Alyra API connection'
WHERE current.`category` = 'nekoproxy'
  AND current.`key` = 'NekoproxyConnection'
  AND legacy.`id` IS NULL;
