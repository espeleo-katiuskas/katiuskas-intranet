-- +goose Up
-- Whether the club processes a type is no longer a flag of its own: it processes the types that
-- have a price (in some year), which is how it was already used. The API still says it
-- (can_process), worked out from the prices.
ALTER TABLE license_types DROP COLUMN can_process;

-- +goose Down
ALTER TABLE license_types ADD COLUMN can_process boolean NOT NULL DEFAULT false;
UPDATE license_types lt SET can_process = EXISTS (
    SELECT 1 FROM license_type_prices p WHERE p.license_type_id = lt.id
);
