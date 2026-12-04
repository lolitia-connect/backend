UPDATE subscribe_proxy_group
SET name = CASE builtin_key
  WHEN 'auto' THEN CASE WHEN name IN ('🌏 Auto', 'Auto') THEN '🌏 Auto' ELSE name END
  WHEN 'direct' THEN CASE WHEN name IN ('🎯 Direct', 'Direct', '直连') THEN '🎯 Direct' ELSE name END
  WHEN 'proxy' THEN CASE WHEN name IN ('🚀 Proxy', 'Proxy', '代理') THEN '🚀 Proxy' ELSE name END
  WHEN 'final' THEN CASE WHEN name IN ('🐠 Final', 'Final') THEN '🐠 Final' ELSE name END
END,
config = CASE WHEN builtin_key = 'auto' THEN JSON_SET(IF(JSON_VALID(config), config, '{}'), '$.hidden', TRUE) ELSE config END
WHERE builtin_key IN ('auto','direct','proxy','final');
