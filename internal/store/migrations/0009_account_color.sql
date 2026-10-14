-- The dashboard shows each account number as one card holding its currency
-- accounts. The card's colour is picked by hand and kept on every account of
-- that number; '' is the bank's default.
ALTER TABLE accounts ADD COLUMN color TEXT NOT NULL DEFAULT '';
