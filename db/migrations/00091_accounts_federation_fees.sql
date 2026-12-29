-- +goose Up
-- The expense account that the club's payments to the federation for licenses are recorded in: at
-- most one account has the mark.
ALTER TABLE accounts ADD COLUMN federation_fees boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX idx_accounts_federation_fees ON accounts(federation_fees) WHERE federation_fees;

-- +goose Down
DROP INDEX idx_accounts_federation_fees;
ALTER TABLE accounts DROP COLUMN federation_fees;
