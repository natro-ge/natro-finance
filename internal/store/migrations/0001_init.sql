-- Initial schema. See PLAN.md section 6.
-- Conventions:
--   * money is INTEGER minor units (tetri / cents), never REAL
--   * timestamps are TEXT 'YYYY-MM-DDTHH:MM:SS' in Asia/Tbilisi local time
--   * card numbers and IBANs are stored masked only

CREATE TABLE accounts (
    id          INTEGER PRIMARY KEY,
    bank        TEXT    NOT NULL CHECK (bank IN ('TBC', 'BOG', 'CASH')),
    name        TEXT    NOT NULL,
    iban_masked TEXT    NOT NULL DEFAULT '',
    currency    TEXT    NOT NULL,
    type        TEXT    NOT NULL DEFAULT 'current'
                CHECK (type IN ('current', 'card', 'savings', 'deposit', 'cash')),
    created_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')),
    UNIQUE (bank, iban_masked, currency)
);

CREATE TABLE cards (
    id         INTEGER PRIMARY KEY,
    account_id INTEGER NOT NULL REFERENCES accounts (id),
    last4      TEXT    NOT NULL,
    label      TEXT    NOT NULL DEFAULT '',
    UNIQUE (account_id, last4)
);

CREATE TABLE categories (
    id        INTEGER PRIMARY KEY,
    name      TEXT    NOT NULL UNIQUE,
    parent_id INTEGER REFERENCES categories (id),
    icon      TEXT    NOT NULL DEFAULT '',
    kind      TEXT    NOT NULL CHECK (kind IN ('expense', 'income', 'transfer'))
);

CREATE TABLE merchants (
    id                       INTEGER PRIMARY KEY,
    normalized_name          TEXT    NOT NULL UNIQUE,
    category_id              INTEGER REFERENCES categories (id),
    ai_suggested_category_id INTEGER REFERENCES categories (id),
    confirmed                INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE rules (
    id          INTEGER PRIMARY KEY,
    field       TEXT    NOT NULL CHECK (field IN ('merchant', 'description', 'counterparty')),
    match_type  TEXT    NOT NULL CHECK (match_type IN ('contains', 'regex', 'equals')),
    pattern     TEXT    NOT NULL,
    category_id INTEGER NOT NULL REFERENCES categories (id),
    priority    INTEGER NOT NULL DEFAULT 0,
    origin      TEXT    NOT NULL CHECK (origin IN ('seed', 'user', 'bot', 'ai')),
    created_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')),
    UNIQUE (field, match_type, pattern, origin)
);

CREATE TABLE transactions (
    id                    INTEGER PRIMARY KEY,
    account_id            INTEGER NOT NULL REFERENCES accounts (id),
    occurred_at           TEXT    NOT NULL,
    posted_at             TEXT,
    amount_minor          INTEGER NOT NULL,           -- signed: negative = money out
    currency              TEXT    NOT NULL,
    amount_gel_minor      INTEGER,                    -- NULL until an FX rate is known
    fx_rate               REAL,
    original_amount_minor INTEGER,                    -- foreign purchase: amount in the original currency
    original_currency     TEXT,
    type                  TEXT    NOT NULL CHECK (type IN (
                              'purchase', 'atm_withdrawal', 'transfer_in', 'transfer_out', 'fx_exchange',
                              'fee', 'interest', 'refund', 'salary', 'other')),
    description           TEXT    NOT NULL DEFAULT '', -- full bank text (masked)
    merchant_raw          TEXT    NOT NULL DEFAULT '',
    merchant_id           INTEGER REFERENCES merchants (id),
    counterparty          TEXT    NOT NULL DEFAULT '',
    counterparty_account  TEXT    NOT NULL DEFAULT '', -- masked IBAN
    category_id           INTEGER REFERENCES categories (id),
    category_origin       TEXT    NOT NULL DEFAULT 'none'
                          CHECK (category_origin IN ('none', 'type', 'rule', 'merchant', 'ai', 'user', 'transfer')),
    status                TEXT    NOT NULL CHECK (status IN (
                              'pending', 'confirmed', 'missing', 'declined', 'not_in_statement')),
    is_internal_transfer  INTEGER NOT NULL DEFAULT 0,
    internal_origin       TEXT    NOT NULL DEFAULT 'auto' CHECK (internal_origin IN ('auto', 'user')),
    transfer_pair_id      INTEGER REFERENCES transactions (id),
    sources               INTEGER NOT NULL DEFAULT 0, -- bitmask, see store.Source*
    statement_ref         TEXT,                       -- bank's own reference, if the statement has one
    import_key            TEXT,                       -- dedupe key for statement rows
    balance_after_minor   INTEGER,
    card_last4            TEXT    NOT NULL DEFAULT '',
    note                  TEXT    NOT NULL DEFAULT '',
    created_at            TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')),
    updated_at            TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')),
    UNIQUE (account_id, import_key)
);

CREATE INDEX transactions_occurred ON transactions (occurred_at);
CREATE INDEX transactions_account_occurred ON transactions (account_id, occurred_at);
CREATE INDEX transactions_merchant ON transactions (merchant_id);
CREATE INDEX transactions_category ON transactions (category_id);
CREATE INDEX transactions_status ON transactions (status);

CREATE TABLE raw_events (
    id                INTEGER PRIMARY KEY,
    client_event_id   TEXT    UNIQUE,
    received_at       TEXT    NOT NULL,
    source            TEXT    NOT NULL,  -- tbc_sms, bog_sms, bog_push, gwallet, tbc_xlsx, bog_xlsx, manual
    sender_or_package TEXT    NOT NULL DEFAULT '',
    body              TEXT    NOT NULL,  -- masked
    parse_status      TEXT    NOT NULL DEFAULT 'pending'
                      CHECK (parse_status IN ('pending', 'parsed', 'failed', 'ignored')),
    parser_version    INTEGER NOT NULL DEFAULT 0,
    error             TEXT    NOT NULL DEFAULT '',
    transaction_id    INTEGER REFERENCES transactions (id)
);

CREATE INDEX raw_events_source ON raw_events (source, received_at);

CREATE TABLE imports (
    id           INTEGER PRIMARY KEY,
    filename     TEXT    NOT NULL,
    bank         TEXT    NOT NULL,
    imported_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')),
    period_from  TEXT,
    period_to    TEXT,
    rows_total   INTEGER NOT NULL DEFAULT 0,
    rows_new     INTEGER NOT NULL DEFAULT 0,
    rows_matched INTEGER NOT NULL DEFAULT 0,
    rows_dupe    INTEGER NOT NULL DEFAULT 0,
    rows_failed  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE budgets (
    id                      INTEGER PRIMARY KEY,
    category_id             INTEGER NOT NULL UNIQUE REFERENCES categories (id),
    monthly_limit_gel_minor INTEGER NOT NULL,
    alert_at                TEXT    NOT NULL DEFAULT '80,100'
);

CREATE TABLE balance_snapshots (
    account_id    INTEGER NOT NULL REFERENCES accounts (id),
    at            TEXT    NOT NULL,
    balance_minor INTEGER NOT NULL,
    source        TEXT    NOT NULL,
    PRIMARY KEY (account_id, at, source)
);

CREATE TABLE fx_rates (
    date        TEXT NOT NULL,    -- YYYY-MM-DD
    currency    TEXT NOT NULL,
    rate_to_gel REAL NOT NULL,    -- GEL per 1 unit of currency
    PRIMARY KEY (date, currency)
);

CREATE TABLE recurring (
    id                   INTEGER PRIMARY KEY,
    merchant_id          INTEGER NOT NULL REFERENCES merchants (id),
    typical_amount_minor INTEGER NOT NULL,
    currency             TEXT    NOT NULL,
    period_days          INTEGER NOT NULL,
    last_seen            TEXT,
    next_expected        TEXT,
    status               TEXT    NOT NULL DEFAULT 'candidate'
                         CHECK (status IN ('candidate', 'confirmed', 'dismissed'))
);

CREATE TABLE alerts_sent (
    kind    TEXT NOT NULL,
    key     TEXT NOT NULL,
    sent_at TEXT NOT NULL,
    PRIMARY KEY (kind, key)
);

CREATE TABLE devices (
    id                 INTEGER PRIMARY KEY,
    name               TEXT NOT NULL,
    upload_public_key  TEXT NOT NULL,
    login_public_key   TEXT NOT NULL,
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')),
    last_seen          TEXT,
    revoked_at         TEXT
);

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
