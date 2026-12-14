-- +goose Up
-- Managing federative licenses the way distributions are managed: what the club can process and
-- at what price, which license types can be requested as an extension of another, and, for each
-- license, whether it is paid, processed and delivered.

-- Whether the club itself can process a type ("tramitar"), and the ages it is for. The age is the
-- one the person reaches in the year the license covers (that year minus the year of birth), so
-- "Infantil" is 0 to 13, "Juvenil" 14 to 17 and the adult ones (A, B and B1, BASICA and PLUS) 18 or
-- more; no bound means no limit on that side, which is what the other types (ZERO, ASEDEB, FAE,
-- FERM, FMM, "Otra") keep. A type the club cannot process is only ever
-- recorded (the license was obtained elsewhere). The catalog is seeded as not processable.
ALTER TABLE license_types
    ADD COLUMN can_process boolean NOT NULL DEFAULT false,
    ADD COLUMN min_age integer CHECK (min_age >= 0),
    ADD COLUMN max_age integer CHECK (max_age >= 0),
    ADD CONSTRAINT license_types_age_range CHECK (min_age IS NULL OR max_age IS NULL OR min_age <= max_age);

UPDATE license_types SET min_age = 0, max_age = 13 WHERE name LIKE '% Infantil';
UPDATE license_types SET min_age = 14, max_age = 17 WHERE name LIKE '% Juvenil';
UPDATE license_types SET min_age = 18 WHERE name LIKE '% BASICA' OR name LIKE '% PLUS';

-- What the club charges for a type, which is set for each calendar year: the price of a license is
-- the one of the year it covers. A type with no row for a year cannot be requested through the club
-- that year. An extension costs the difference of the two prices of its year, so the one extended
-- into is always dearer (checked in Go when a price or an extension is set).
CREATE TABLE license_type_prices (
    license_type_id bigint NOT NULL REFERENCES license_types(id) ON DELETE CASCADE,
    year            integer NOT NULL CHECK (year BETWEEN 1900 AND 2200),
    price           numeric(10, 2) NOT NULL CHECK (price >= 0),
    PRIMARY KEY (license_type_id, year)
);

-- Which type can be requested as an extension ("ampliación") of which: a row says that a license
-- of from_type_id can be extended to to_type_id. A zone extends to a larger one (A < B < B1) and a
-- coverage to a larger one (BASICA < PLUS), within the same age band.
CREATE TABLE license_type_extensions (
    from_type_id bigint NOT NULL REFERENCES license_types(id) ON DELETE CASCADE,
    to_type_id   bigint NOT NULL REFERENCES license_types(id) ON DELETE CASCADE,
    PRIMARY KEY (from_type_id, to_type_id),
    CHECK (from_type_id <> to_type_id)
);

WITH t AS (
    SELECT id,
           split_part(name, ' ', 3) AS band,
           CASE split_part(name, ' ', 1) WHEN 'A' THEN 1 WHEN 'B' THEN 2 WHEN 'B1' THEN 3 END AS zone,
           CASE split_part(name, ' ', 2) WHEN 'BASICA' THEN 1 WHEN 'PLUS' THEN 2 END AS coverage
    FROM license_types
    WHERE split_part(name, ' ', 1) IN ('A', 'B', 'B1')
      AND split_part(name, ' ', 2) IN ('BASICA', 'PLUS')
)
INSERT INTO license_type_extensions (from_type_id, to_type_id)
SELECT f.id, g.id
FROM t f JOIN t g ON g.band = f.band
 AND g.zone >= f.zone AND g.coverage >= f.coverage
 AND (g.zone > f.zone OR g.coverage > f.coverage);

-- price is what the club charged (frozen when the license is entered, from the prices above), NULL for a license the club
-- did not collect. Paid means transaction_id is set. processed_on is when the club (or the
-- federation) issued it and delivered_on when it reached the person; a license is not delivered
-- before it is processed. extends_license_id is the license this one extends, at most once each.
ALTER TABLE licenses
    ADD COLUMN price numeric(10, 2) CHECK (price >= 0),
    ADD COLUMN processed_on date,
    ADD COLUMN delivered_on date,
    ADD COLUMN extends_license_id bigint REFERENCES licenses(id),
    ADD CONSTRAINT licenses_delivered_needs_processed CHECK (delivered_on IS NULL OR processed_on IS NOT NULL);

-- Every license recorded so far already exists, so it is processed and delivered.
UPDATE licenses SET processed_on = issued_date, delivered_on = issued_date;

CREATE UNIQUE INDEX licenses_extends_license_id_key ON licenses(extends_license_id)
    WHERE extends_license_id IS NOT NULL;

-- +goose Down
DROP INDEX licenses_extends_license_id_key;
ALTER TABLE licenses
    DROP COLUMN extends_license_id,
    DROP COLUMN delivered_on,
    DROP COLUMN processed_on,
    DROP COLUMN price;
DROP TABLE license_type_extensions;
DROP TABLE license_type_prices;
ALTER TABLE license_types DROP COLUMN max_age, DROP COLUMN min_age, DROP COLUMN can_process;
