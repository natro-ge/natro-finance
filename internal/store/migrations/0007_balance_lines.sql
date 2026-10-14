-- BoG statements carry a "ნაშთი" (balance) line after each day's rows. They
-- were stored as unreadable rows; they're balances, read as such since.
DELETE FROM raw_events
WHERE parse_status = 'failed' AND source = 'bog_xlsx' AND error LIKE '%"ნაშთი"%';
