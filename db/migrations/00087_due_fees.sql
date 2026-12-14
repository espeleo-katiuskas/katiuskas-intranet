-- +goose Up
-- What the annual due costs depends on the age the person turns in the year it covers (the year of
-- the due minus the year of birth). A band is an inclusive range of ages with its amount; the ages
-- of two bands never overlap, and an open maximum means "and over". Not tied to a year: changing
-- an amount changes what is asked from then on, and the dues already recorded keep their payment.
CREATE TABLE due_fees (
    id         bigserial PRIMARY KEY,
    min_age    integer NOT NULL DEFAULT 0 CHECK (min_age >= 0),
    max_age    integer,
    amount     numeric(10, 2) NOT NULL CHECK (amount >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT due_fees_ages_check CHECK (max_age IS NULL OR max_age >= min_age),
    CONSTRAINT due_fees_no_overlap EXCLUDE USING gist (
        int4range(min_age, COALESCE(max_age + 1, 2147483647)) WITH &&
    )
);

INSERT INTO due_fees (min_age, max_age, amount) VALUES
    (0, 10, 0),
    (11, 13, 10),
    (14, 17, 20),
    (18, NULL, 50);

-- A band that costs nothing has nothing to pay, so a due of it is recorded with no transaction:
-- a due is tied to a transaction only when something was paid.
ALTER TABLE membership_dues ALTER COLUMN transaction_id DROP NOT NULL;

-- +goose Down
DELETE FROM membership_dues WHERE transaction_id IS NULL;
ALTER TABLE membership_dues ALTER COLUMN transaction_id SET NOT NULL;
DROP TABLE due_fees;
