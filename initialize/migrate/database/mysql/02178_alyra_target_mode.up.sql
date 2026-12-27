ALTER TABLE `alyra_bindings` ADD COLUMN `target_port_manual` BOOLEAN NOT NULL DEFAULT FALSE;

-- Do not overwrite targets of previously unsynced, pinned or unclassified forwards.
UPDATE `alyra_bindings` SET `target_port_manual` = TRUE
WHERE NOT `sync_on_save` OR COALESCE(`managed_target_port`, 0) = 0;

ALTER TABLE `alyra_bindings` DROP COLUMN `sync_on_save`, DROP COLUMN `managed_target_port`;
