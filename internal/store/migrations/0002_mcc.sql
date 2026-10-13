-- Merchant category code of card operations (both banks print it), used as a
-- categorization fallback when no merchant rule matches.
ALTER TABLE transactions ADD COLUMN mcc TEXT NOT NULL DEFAULT '';
