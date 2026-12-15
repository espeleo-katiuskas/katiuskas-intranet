-- +goose Up
-- The date of a license is the day it was processed (processed_on): the day the club sent the
-- request to the federation, from which the person is federated. issued_date held the day it was
-- asked for, which for the club is the day it was paid (the payment has its own date), so it only
-- repeated other data. A license not processed yet has no date of its own.
ALTER TABLE licenses DROP COLUMN issued_date;

-- +goose Down
ALTER TABLE licenses ADD COLUMN issued_date date;
UPDATE licenses l SET issued_date = COALESCE(
    l.processed_on,
    (SELECT t.occurred_at::date FROM transactions t WHERE t.id = l.transaction_id),
    l.created_at::date);
ALTER TABLE licenses ALTER COLUMN issued_date SET NOT NULL;
