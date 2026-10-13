-- When a merchant was last sent for an AI category suggestion, so each
-- merchant is asked about once (PLAN.md section 7.6, step 4).
ALTER TABLE merchants ADD COLUMN ai_checked_at TEXT;
