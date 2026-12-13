-- +goose Up
-- +goose StatementBegin

-- Counted per day rather than one row per request: the list only needs
-- how often a path missed, and scanners can send thousands of misses.
CREATE TABLE analytics_not_found (
    day         TEXT    NOT NULL,
    path        TEXT    NOT NULL,
    agent_class TEXT    NOT NULL,
    hits        INTEGER NOT NULL,
    last_seen   INTEGER NOT NULL,
    PRIMARY KEY (day, path, agent_class)
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE analytics_not_found;

-- +goose StatementEnd
