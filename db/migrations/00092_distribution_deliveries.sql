-- +goose Up
-- The deliveries of a distribution as they happened, one entry each, like its payments: when, who
-- wrote it down, whose order it was for, who got it, what and how many units, and which numbers.
-- Undoing a delivery, or taking units back, writes an entry with a negative quantity and nobody who
-- got it. unit_id goes null if the order is deleted; the entry stays.
CREATE TABLE distribution_deliveries (
    id               bigserial PRIMARY KEY,
    distribution_id  bigint NOT NULL REFERENCES distributions(id) ON DELETE RESTRICT,
    unit_id          bigint REFERENCES distribution_units(id) ON DELETE RESTRICT,
    beneficiary_id   bigint NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    description      text NOT NULL,
    quantity         integer NOT NULL CHECK (quantity <> 0),
    identifiers      text[] NOT NULL DEFAULT '{}',
    occurred_at      timestamptz NOT NULL DEFAULT now(),
    recorded_by_id   bigint NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    picked_up_by_id  bigint REFERENCES users(id) ON DELETE RESTRICT
);
CREATE INDEX idx_distribution_deliveries_distribution ON distribution_deliveries(distribution_id, occurred_at, id);

-- What was already handed out, as one entry per order at the time of its last delivery (the earlier
-- ones weren't kept); the numbers keep their own time, so they make one entry for each.
INSERT INTO distribution_deliveries (distribution_id, unit_id, beneficiary_id, description, quantity, identifiers, occurred_at, recorded_by_id, picked_up_by_id)
SELECT n.distribution_id, n.id, n.beneficiary_id, COALESCE(a.name, d.name),
       COALESCE(i.quantity, n.picked_up_quantity), COALESCE(i.identifiers, '{}'),
       COALESCE(i.delivered_at, n.picked_up_at), n.pickup_recorded_by_id, n.picked_up_by_id
FROM distribution_units n
JOIN distributions d ON d.id = n.distribution_id
LEFT JOIN distribution_articles a ON a.id = n.article_id
LEFT JOIN (
    SELECT unit_id, delivered_at, count(*)::integer AS quantity, array_agg(identifier ORDER BY id) AS identifiers
    FROM distribution_unit_identifiers WHERE delivered_at IS NOT NULL
    GROUP BY unit_id, delivered_at
) i ON i.unit_id = n.id
WHERE n.picked_up_quantity > 0 AND n.pickup_recorded_by_id IS NOT NULL;

-- +goose Down
DROP TABLE distribution_deliveries;
