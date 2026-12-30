ALTER TABLE `server_config_overrides`
    ADD COLUMN `sse_heartbeat_interval` bigint DEFAULT NULL;
