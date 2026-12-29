ALTER TABLE `servers`
    ADD COLUMN `update_nonce` varchar(255) NOT NULL DEFAULT '',
    ADD COLUMN `update_version` varchar(255) NOT NULL DEFAULT '',
    ADD COLUMN `last_update_at` datetime(3) DEFAULT NULL,
    ADD COLUMN `last_update_status` varchar(255) NOT NULL DEFAULT '',
    ADD COLUMN `last_update_version` varchar(255) NOT NULL DEFAULT '',
    ADD COLUMN `last_update_error` varchar(2048) NOT NULL DEFAULT '';
