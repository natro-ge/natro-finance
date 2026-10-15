-- Phase 5 (PLAN.md section 14): editable categories, payments shared with
-- other people, savings goals.

-- Built-in categories keep their identity when renamed: the code finds them
-- (ATM, fee and transfer categories, the MCC fallback, seed rules) by the name
-- they were seeded with. '' for categories the user added.
ALTER TABLE categories ADD COLUMN builtin TEXT NOT NULL DEFAULT '';
UPDATE categories SET builtin = name WHERE name IN (
	'Groceries', 'Restaurants & Cafés', 'Food delivery', 'Taxi', 'Fuel', 'Public transport', 'Utilities',
	'Mobile & Internet', 'Rent', 'Health & Pharmacy', 'Shopping', 'Entertainment', 'Subscriptions', 'Travel',
	'Education', 'Gifts', 'Fees & Interest', 'Cash withdrawals', 'Transfers (internal)', 'Income: Salary',
	'Income: Other', 'Transfers to people', 'Personal care', 'Government & fees');
CREATE UNIQUE INDEX categories_builtin ON categories (builtin) WHERE builtin != '';

-- Part of a payment that someone else owes back ("Nino owes 40 of the
-- dinner"). Open and paid shares aren't your spending; a forgiven one is.
CREATE TABLE shares (
    id             INTEGER PRIMARY KEY,
    transaction_id INTEGER NOT NULL REFERENCES transactions (id) ON DELETE CASCADE,
    person         TEXT    NOT NULL,
    amount_minor   INTEGER NOT NULL CHECK (amount_minor > 0), -- in the payment's currency
    status         TEXT    NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'paid', 'forgiven')),
    repaid_by      INTEGER REFERENCES transactions (id) ON DELETE SET NULL, -- the money that came back
    settled_at     TEXT,
    created_at     TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime'))
);
CREATE INDEX shares_transaction ON shares (transaction_id);
CREATE INDEX shares_repaid ON shares (repaid_by);

-- The sum of a payment's open and paid shares (positive, in its currency),
-- kept in step with the shares table, so totals count only your part.
ALTER TABLE transactions ADD COLUMN shared_minor INTEGER NOT NULL DEFAULT 0;

-- Savings goals follow the balances of the accounts and hand-added items
-- linked to them.
CREATE TABLE goals (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL,
    target_minor INTEGER NOT NULL CHECK (target_minor > 0),
    currency     TEXT    NOT NULL DEFAULT 'GEL',
    target_date  TEXT,             -- YYYY-MM-DD, optional
    start_date   TEXT    NOT NULL, -- YYYY-MM-DD: the pace counts from here
    archived     INTEGER NOT NULL DEFAULT 0,
    created_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime'))
);

CREATE TABLE goal_links (
    goal_id    INTEGER NOT NULL REFERENCES goals (id) ON DELETE CASCADE,
    account_id INTEGER REFERENCES accounts (id),
    item_id    INTEGER REFERENCES manual_items (id) ON DELETE CASCADE,
    CHECK ((account_id IS NULL) != (item_id IS NULL))
);
CREATE UNIQUE INDEX goal_links_unique ON goal_links (goal_id, COALESCE(account_id, 0), COALESCE(item_id, 0));
