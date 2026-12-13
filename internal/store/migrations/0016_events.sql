-- What happened, for the connector's /events (internal/connect/events.go): a
-- large payment, salary, a budget at 80%, a bill due, the weekly summary. key
-- makes each one once ("budget80|Food|2026-12"); id is the cursor a reader
-- keeps. Read-only to the connector's readers, like the rest of it.
CREATE TABLE events (
    id    INTEGER PRIMARY KEY AUTOINCREMENT,
    at    TEXT NOT NULL,           -- Tbilisi time
    kind  TEXT NOT NULL,
    key   TEXT NOT NULL UNIQUE,
    line  TEXT NOT NULL,           -- one short line
    text  TEXT NOT NULL DEFAULT '',-- more, for summaries
    ids   TEXT NOT NULL DEFAULT '' -- transaction ids it's about, comma-separated
);
