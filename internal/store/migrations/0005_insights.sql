-- Phase 3 insights (PLAN.md 7.4–7.8).

-- Things the app can't see, valued by hand for net worth: an account at
-- another bank, a loan, savings elsewhere. Debts keep positive values.
CREATE TABLE manual_items (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL CHECK (kind IN ('asset', 'debt')),
    currency    TEXT NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime'))
);

CREATE TABLE manual_values (
    item_id     INTEGER NOT NULL REFERENCES manual_items (id) ON DELETE CASCADE,
    date        TEXT    NOT NULL, -- YYYY-MM-DD the value is as of
    value_minor INTEGER NOT NULL,
    PRIMARY KEY (item_id, date)
);

-- A statement's closing balance applies at the end of its last day (it
-- follows booking, while rows carry the card time).
UPDATE OR REPLACE balance_snapshots SET at = substr(at, 1, 10) || 'T23:59:59' WHERE source = 'statement';

-- Recurring charges (subscriptions and bills). The first schema keyed them by
-- merchant only; bills paid by transfer (rent) have a counterparty instead,
-- and one merchant can bill several plans. Nothing wrote to it yet.
DROP TABLE recurring;
CREATE TABLE recurring (
    id                   INTEGER PRIMARY KEY,
    match_key            TEXT    NOT NULL, -- 'm:<merchant id>' or 'c:<counterparty account or name>'
    name                 TEXT    NOT NULL,
    merchant_id          INTEGER REFERENCES merchants (id),
    category_id          INTEGER REFERENCES categories (id),
    typical_amount_minor INTEGER NOT NULL, -- positive, in currency
    currency             TEXT    NOT NULL,
    typical_gel_minor    INTEGER NOT NULL DEFAULT 0,
    period               TEXT    NOT NULL CHECK (period IN ('weekly', 'monthly', 'quarterly', 'yearly')),
    charges              INTEGER NOT NULL DEFAULT 0,
    first_seen           TEXT    NOT NULL,
    last_seen            TEXT    NOT NULL,
    next_expected        TEXT    NOT NULL, -- YYYY-MM-DD
    status               TEXT    NOT NULL DEFAULT 'candidate'
                         CHECK (status IN ('candidate', 'confirmed', 'dismissed')),
    updated_at           TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime'))
);

CREATE INDEX recurring_key ON recurring (match_key);
