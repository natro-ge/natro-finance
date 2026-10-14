-- Cards were only learned by imports made after card learning existed, so
-- statements imported before it left the table empty. SMS name just the
-- card, so without it a payment in another currency can't be booked.
INSERT OR IGNORE INTO cards (account_id, last4)
    SELECT DISTINCT account_id, card_last4 FROM transactions
    WHERE card_last4 != '' AND (sources & 16) != 0; -- 16 = statement

-- Monthly bills whose amount changes (utilities, top-ups): detected per
-- calendar month rather than by a fixed price.
ALTER TABLE recurring ADD COLUMN amount_varies INTEGER NOT NULL DEFAULT 0;
