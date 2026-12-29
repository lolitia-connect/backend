ALTER TABLE `servers`
    DROP COLUMN `last_update_error`,
    DROP COLUMN `last_update_version`,
    DROP COLUMN `last_update_status`,
    DROP COLUMN `last_update_at`,
    DROP COLUMN `update_version`,
    DROP COLUMN `update_nonce`;
