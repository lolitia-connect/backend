CREATE TABLE IF NOT EXISTS `subscribe_rule_set` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `name` varchar(255) NOT NULL DEFAULT '',
  `description` varchar(500) DEFAULT NULL,
  `type` varchar(32) NOT NULL DEFAULT 'list',
  `url` text NOT NULL,
  `rules` json DEFAULT NULL,
  `config` json NOT NULL,
  `behavior` varchar(32) NOT NULL DEFAULT '',
  `format` varchar(32) NOT NULL DEFAULT '',
  `interval` int NOT NULL DEFAULT 86400,
  `enabled` tinyint(1) NOT NULL DEFAULT 1,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS `subscribe_proxy_group` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `name` varchar(255) NOT NULL DEFAULT '',
  `description` varchar(500) DEFAULT NULL,
  `type` varchar(32) NOT NULL DEFAULT 'select',
  `config` text NOT NULL,
  `rule_set_ids` json DEFAULT NULL,
  `parent_id` bigint DEFAULT NULL,
  `sort` int NOT NULL DEFAULT 0,
  `preference` varchar(32) NOT NULL DEFAULT 'proxy-first',
  `builtin_key` varchar(32) NOT NULL DEFAULT '',
  `enabled` tinyint(1) NOT NULL DEFAULT 1,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_subscribe_proxy_group_parent_id` (`parent_id`),
  KEY `idx_subscribe_proxy_group_builtin_key` (`builtin_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS `subscribe_route` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `name` varchar(255) NOT NULL DEFAULT '',
  `description` varchar(500) DEFAULT NULL,
  `type` varchar(32) NOT NULL DEFAULT 'rule',
  `config` text NOT NULL,
  `enabled` tinyint(1) NOT NULL DEFAULT 1,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

ALTER TABLE `subscribe_application`
  ADD COLUMN `rule_set_ids` json DEFAULT NULL,
  ADD COLUMN `proxy_group_ids` json DEFAULT NULL,
  ADD COLUMN `route_ids` json DEFAULT NULL;

INSERT INTO `subscribe_proxy_group` (`name`, `description`, `type`, `config`, `rule_set_ids`, `parent_id`, `sort`, `preference`, `builtin_key`, `enabled`, `created_at`, `updated_at`)
SELECT '🚀 Proxy', '系统内置代理出口分组', 'select', '{}', JSON_ARRAY(), NULL, 0, '', 'proxy', 1, NOW(6), NOW(6)
WHERE NOT EXISTS (SELECT 1 FROM `subscribe_proxy_group` WHERE `builtin_key` = 'proxy');
INSERT INTO `subscribe_proxy_group` (`name`, `description`, `type`, `config`, `rule_set_ids`, `parent_id`, `sort`, `preference`, `builtin_key`, `enabled`, `created_at`, `updated_at`)
SELECT '🎯 Direct', '系统内置直连出口分组', 'select', '{}', JSON_ARRAY(), NULL, 0, '', 'direct', 1, NOW(6), NOW(6)
WHERE NOT EXISTS (SELECT 1 FROM `subscribe_proxy_group` WHERE `builtin_key` = 'direct');

UPDATE `subscribe_proxy_group` AS child
JOIN `subscribe_proxy_group` AS outlet ON outlet.`id` = child.`parent_id`
SET child.`parent_id` = NULL,
    child.`preference` = CASE outlet.`builtin_key` WHEN 'direct' THEN 'direct-first' ELSE 'proxy-first' END
WHERE outlet.`builtin_key` IN ('proxy', 'direct') AND child.`builtin_key` = '';
UPDATE `subscribe_proxy_group`
SET `enabled` = TRUE, `parent_id` = NULL, `preference` = ''
WHERE `builtin_key` IN ('proxy', 'direct');

UPDATE `subscribe_proxy_group` AS g JOIN (
  SELECT id FROM `subscribe_proxy_group`
  WHERE `builtin_key` = '' AND
    (`name` IN ('🌏 Auto','Auto') OR (`type` IN ('url-test','urltest') AND JSON_CONTAINS(IF(JSON_VALID(`config`),`config`,'{}'), 'true', '$.nodes_only') = 1))
    AND NOT EXISTS (SELECT 1 FROM `subscribe_proxy_group` WHERE `builtin_key`='auto')
  ORDER BY CASE WHEN JSON_CONTAINS(IF(JSON_VALID(`config`),`config`,'{}'), 'true', '$.nodes_only') = 1 THEN 0 ELSE 1 END, id LIMIT 1
) candidate ON g.id = candidate.id
SET g.`builtin_key` = 'auto', g.`type` = 'url-test', g.`parent_id` = NULL, g.`preference` = '', g.`enabled` = TRUE,
    g.`config` = JSON_SET(IF(JSON_VALID(g.`config`),g.`config`,'{}'), '$.hidden', TRUE);

UPDATE `subscribe_proxy_group` AS g JOIN (
  SELECT id FROM `subscribe_proxy_group`
  WHERE `builtin_key` = '' AND (`name` IN ('🐠 Final','Final') OR JSON_CONTAINS(IF(JSON_VALID(`config`),`config`,'{}'), 'true', '$.fallback') = 1)
    AND NOT EXISTS (SELECT 1 FROM `subscribe_proxy_group` WHERE `builtin_key`='final')
  ORDER BY CASE WHEN JSON_CONTAINS(IF(JSON_VALID(`config`),`config`,'{}'), 'true', '$.fallback') = 1 THEN 0 ELSE 1 END, id LIMIT 1
) candidate ON g.id = candidate.id
SET g.`builtin_key` = 'final', g.`parent_id` = NULL, g.`preference` = '', g.`enabled` = TRUE;

INSERT INTO `subscribe_proxy_group` (`name`, `type`, `config`, `rule_set_ids`, `parent_id`, `sort`, `preference`, `builtin_key`, `enabled`, `created_at`, `updated_at`)
SELECT '🌏 Auto', 'url-test', '{"hidden":true}', JSON_ARRAY(), NULL, 0, '', 'auto', TRUE, NOW(6), NOW(6)
WHERE NOT EXISTS (SELECT 1 FROM `subscribe_proxy_group` WHERE `builtin_key`='auto');
INSERT INTO `subscribe_proxy_group` (`name`, `type`, `config`, `rule_set_ids`, `parent_id`, `sort`, `preference`, `builtin_key`, `enabled`, `created_at`, `updated_at`)
SELECT '🐠 Final', 'select', '{}', JSON_ARRAY(), NULL, 0, '', 'final', TRUE, NOW(6), NOW(6)
WHERE NOT EXISTS (SELECT 1 FROM `subscribe_proxy_group` WHERE `builtin_key`='final');

UPDATE `subscribe_proxy_group` AS child JOIN `subscribe_proxy_group` AS parent ON child.`parent_id`=parent.`id`
SET child.`parent_id`=NULL WHERE parent.`builtin_key` IN ('auto','final');

UPDATE `subscribe_proxy_group`
SET `name` = CASE `builtin_key`
  WHEN 'auto' THEN IF(`name` IN ('🌏 Auto', 'Auto'), '🌏 Auto', `name`)
  WHEN 'direct' THEN IF(`name` IN ('🎯 Direct', 'Direct', '直连'), '🎯 Direct', `name`)
  WHEN 'proxy' THEN IF(`name` IN ('🚀 Proxy', 'Proxy', '代理'), '🚀 Proxy', `name`)
  WHEN 'final' THEN IF(`name` IN ('🐠 Final', 'Final'), '🐠 Final', `name`)
END
WHERE `builtin_key` IN ('auto','direct','proxy','final');

UPDATE `subscribe_proxy_group` AS g
JOIN (
  SELECT id, ROW_NUMBER() OVER (
    PARTITION BY parent_id
    ORDER BY CASE builtin_key WHEN 'auto' THEN 0 WHEN 'direct' THEN 1 WHEN 'proxy' THEN 2 WHEN 'final' THEN 4 ELSE 3 END,
      COALESCE(
        CAST(CASE WHEN JSON_UNQUOTE(JSON_EXTRACT(IF(JSON_VALID(config), config, '{}'), '$.display_order')) REGEXP '^[0-9]{1,10}$'
          THEN JSON_UNQUOTE(JSON_EXTRACT(IF(JSON_VALID(config), config, '{}'), '$.display_order')) END AS UNSIGNED), id
      ), id
  ) AS sort_position
  FROM `subscribe_proxy_group`
) AS ranks ON ranks.id = g.id
SET g.`sort` = ranks.sort_position;
