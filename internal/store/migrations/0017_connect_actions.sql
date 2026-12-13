-- What the connector's few writes did (internal/connect/actions.go): each one,
-- by whom ("Natro"), and how to put it back for 10 minutes. The dashboard can
-- show where a change came from.
CREATE TABLE connect_actions (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    at      TEXT NOT NULL,            -- Tbilisi time
    by_who  TEXT NOT NULL,
    action  TEXT NOT NULL,            -- cash, categorize, note
    tx_id   INTEGER NOT NULL,
    before  TEXT NOT NULL DEFAULT '', -- JSON: what undo puts back
    undone  INTEGER NOT NULL DEFAULT 0
);
