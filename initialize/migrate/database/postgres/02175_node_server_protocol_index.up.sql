-- The server user roster filters nodes by server and protocol instance before
-- rebuilding the cached user list. Keep that lookup index-backed as the node
-- table grows.

CREATE INDEX IF NOT EXISTS idx_nodes_server_protocol_instance
    ON nodes (server_id, protocol, protocol_id);
