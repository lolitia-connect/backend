UPDATE `system` AS current
LEFT JOIN `system` AS legacy ON legacy.`key` = 'NekoproxyConnection'
SET current.`category` = 'nekoproxy',
    current.`key` = 'NekoproxyConnection',
    current.`value` = JSON_OBJECT(
        'api_url', JSON_UNQUOTE(JSON_EXTRACT(current.`value`, '$.api_url')),
        'api_token', JSON_UNQUOTE(JSON_EXTRACT(current.`value`, '$.api_key'))
    ),
    current.`desc` = 'Nekoproxy API connection'
WHERE current.`category` = 'alyra'
  AND current.`key` = 'AlyraConnection'
  AND legacy.`id` IS NULL;

ALTER TABLE `alyra_bindings` DROP FOREIGN KEY `alyra_bindings_nodes_alyra_binding`;
ALTER TABLE `alyra_bindings` RENAME INDEX `alyrabinding_api_url_forward_id` TO `nekoproxy_bindings_api_url_forward_id`;
ALTER TABLE `alyra_bindings` RENAME INDEX `alyra_bindings_node_id` TO `nekoproxy_bindings_node_id`;
ALTER TABLE `alyra_bindings`
    ADD CONSTRAINT `nekoproxy_bindings_node_fk` FOREIGN KEY (`node_id`) REFERENCES `nodes` (`id`) ON DELETE CASCADE;

RENAME TABLE `alyra_bindings` TO `nekoproxy_bindings`;
