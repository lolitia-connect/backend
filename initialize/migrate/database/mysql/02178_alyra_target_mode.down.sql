ALTER TABLE `alyra_bindings`
    ADD COLUMN `sync_on_save` BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN `managed_target_port` SMALLINT UNSIGNED NULL;

UPDATE `alyra_bindings` SET `managed_target_port` = 0 WHERE `target_port_manual`;
ALTER TABLE `alyra_bindings` DROP COLUMN `target_port_manual`;
