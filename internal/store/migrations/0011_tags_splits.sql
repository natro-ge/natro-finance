-- Tags and category splits (PLAN.md section 14, Phase 5).

-- Tags cut across categories ("Batumi trip"): a transaction can have any
-- number of them. A tag lives while something carries it.
CREATE TABLE tags (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime'))
);

CREATE TABLE transaction_tags (
    transaction_id INTEGER NOT NULL REFERENCES transactions (id) ON DELETE CASCADE,
    tag_id         INTEGER NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
    PRIMARY KEY (transaction_id, tag_id)
) WITHOUT ROWID;
CREATE INDEX transaction_tags_tag ON transaction_tags (tag_id);

-- Parts of a transaction booked to other categories than its own ("30 of the
-- supermarket bill was household"). Its own category keeps what they leave.
CREATE TABLE splits (
    id             INTEGER PRIMARY KEY,
    transaction_id INTEGER NOT NULL REFERENCES transactions (id) ON DELETE CASCADE,
    category_id    INTEGER NOT NULL REFERENCES categories (id),
    amount_minor   INTEGER NOT NULL CHECK (amount_minor != 0), -- signed like the transaction, in its currency
    created_at     TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime'))
);
CREATE INDEX splits_transaction ON splits (transaction_id);
CREATE INDEX splits_category ON splits (category_id);

-- The sum of a transaction's splits (signed), kept in step with the splits
-- table.
ALTER TABLE transactions ADD COLUMN split_minor INTEGER NOT NULL DEFAULT 0;

-- Transactions as totals count them, one row per category: the transaction's
-- own category with what its splits leave (no row when they take it all),
-- then each split. Each row carries the transaction's columns, so a query's
-- conditions on them (the date range) reach both halves and their indexes.
CREATE VIEW tx_parts AS
    SELECT t.*, t.category_id AS part_category_id, t.amount_minor - t.split_minor AS part_minor
    FROM transactions t WHERE t.split_minor = 0 OR t.amount_minor != t.split_minor
    UNION ALL
    SELECT t.*, s.category_id, s.amount_minor
    FROM splits s JOIN transactions t ON t.id = s.transaction_id;

-- A statement or a later capture can change the amount (a hold settles lower).
-- The transaction's own category absorbs that; when the splits no longer fit,
-- they shrink in proportion to fill the new amount.
CREATE TRIGGER splits_fit AFTER UPDATE OF amount_minor ON transactions
WHEN NEW.split_minor != 0 AND (NEW.amount_minor = 0 OR (NEW.amount_minor < 0) != (NEW.split_minor < 0)
    OR abs(NEW.split_minor) > abs(NEW.amount_minor))
BEGIN
    DELETE FROM splits WHERE transaction_id = NEW.id AND amount_minor * NEW.amount_minor / NEW.split_minor = 0;
    UPDATE splits SET amount_minor = amount_minor * NEW.amount_minor / NEW.split_minor WHERE transaction_id = NEW.id;
    UPDATE transactions SET split_minor = (SELECT COALESCE(SUM(amount_minor), 0) FROM splits WHERE transaction_id = NEW.id)
    WHERE id = NEW.id;
END;
