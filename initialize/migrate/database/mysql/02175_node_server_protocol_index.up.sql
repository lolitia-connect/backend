-- The server user roster filters nodes by server and protocol instance before
-- rebuilding the cached user list. Keep that lookup index-backed as the node
-- table grows.

SET @index_exists = (SELECT COUNT(1) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'nodes' AND INDEX_NAME = 'idx_nodes_server_protocol_instance');
SET @sql = IF(@index_exists = 0, 'CREATE INDEX idx_nodes_server_protocol_instance ON nodes (server_id, protocol, protocol_id)', 'SELECT 1');
PREPARE stmt FROM @sql;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
