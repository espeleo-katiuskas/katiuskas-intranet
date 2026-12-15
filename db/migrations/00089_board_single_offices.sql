-- +goose Up
-- There is only one president, one secretary and one treasurer at a time: two terms of the same
-- one of these positions cannot overlap, whoever holds them. Vice presidents and vocales can be
-- several. (A person never holds two terms at once either: board_members_user_id_period_excl.)
ALTER TABLE board_members
    ADD CONSTRAINT board_members_single_office_excl
    EXCLUDE USING gist (position WITH =, period WITH &&)
    WHERE (position IN ('president', 'secretary', 'treasurer'));

-- +goose Down
ALTER TABLE board_members DROP CONSTRAINT board_members_single_office_excl;
