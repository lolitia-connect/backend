ALTER TABLE servers
    ADD COLUMN update_nonce varchar NOT NULL DEFAULT '',
    ADD COLUMN update_version varchar NOT NULL DEFAULT '',
    ADD COLUMN last_update_at timestamptz,
    ADD COLUMN last_update_status varchar NOT NULL DEFAULT '',
    ADD COLUMN last_update_version varchar NOT NULL DEFAULT '',
    ADD COLUMN last_update_error varchar(2048) NOT NULL DEFAULT '';
