-- +goose Up
-- Every foreign key is ON DELETE RESTRICT (a test checks it): what migration 00085 left as CASCADE
-- or as the default is made explicit. A license type is never deleted, and neither is a license
-- that another one extends.
ALTER TABLE license_type_extensions
    DROP CONSTRAINT license_type_extensions_from_type_id_fkey,
    DROP CONSTRAINT license_type_extensions_to_type_id_fkey,
    ADD CONSTRAINT license_type_extensions_from_type_id_fkey
        FOREIGN KEY (from_type_id) REFERENCES license_types(id) ON DELETE RESTRICT,
    ADD CONSTRAINT license_type_extensions_to_type_id_fkey
        FOREIGN KEY (to_type_id) REFERENCES license_types(id) ON DELETE RESTRICT;

ALTER TABLE license_type_prices
    DROP CONSTRAINT license_type_prices_license_type_id_fkey,
    ADD CONSTRAINT license_type_prices_license_type_id_fkey
        FOREIGN KEY (license_type_id) REFERENCES license_types(id) ON DELETE RESTRICT;

ALTER TABLE licenses
    DROP CONSTRAINT licenses_extends_license_id_fkey,
    ADD CONSTRAINT licenses_extends_license_id_fkey
        FOREIGN KEY (extends_license_id) REFERENCES licenses(id) ON DELETE RESTRICT;

-- +goose Down
ALTER TABLE licenses
    DROP CONSTRAINT licenses_extends_license_id_fkey,
    ADD CONSTRAINT licenses_extends_license_id_fkey
        FOREIGN KEY (extends_license_id) REFERENCES licenses(id);

ALTER TABLE license_type_prices
    DROP CONSTRAINT license_type_prices_license_type_id_fkey,
    ADD CONSTRAINT license_type_prices_license_type_id_fkey
        FOREIGN KEY (license_type_id) REFERENCES license_types(id) ON DELETE CASCADE;

ALTER TABLE license_type_extensions
    DROP CONSTRAINT license_type_extensions_from_type_id_fkey,
    DROP CONSTRAINT license_type_extensions_to_type_id_fkey,
    ADD CONSTRAINT license_type_extensions_from_type_id_fkey
        FOREIGN KEY (from_type_id) REFERENCES license_types(id) ON DELETE CASCADE,
    ADD CONSTRAINT license_type_extensions_to_type_id_fkey
        FOREIGN KEY (to_type_id) REFERENCES license_types(id) ON DELETE CASCADE;
