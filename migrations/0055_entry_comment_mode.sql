-- +goose Up
-- +goose StatementBegin

-- 'default' follows weblogs.comment_mode; 'open' / 'moderated' / 'closed'
-- override it for this entry. accept_comments = 0 maps to 'closed' and 1 to
-- 'default', which reproduces the old outcome for every entry: the old rule
-- let a closed weblog win over the flag and the flag win over an open or
-- moderated weblog.
ALTER TABLE entries ADD COLUMN comment_mode TEXT NOT NULL DEFAULT 'default';
UPDATE entries SET comment_mode = 'closed' WHERE accept_comments = 0;
ALTER TABLE entries DROP COLUMN accept_comments;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

-- Lossy: per-entry 'open' / 'moderated' overrides have no boolean form and
-- fall back to accepting under the weblog's mode.
ALTER TABLE entries ADD COLUMN accept_comments INTEGER NOT NULL DEFAULT 1;
UPDATE entries SET accept_comments = 0 WHERE comment_mode = 'closed';
ALTER TABLE entries DROP COLUMN comment_mode;

-- +goose StatementEnd
