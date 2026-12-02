-- The lowest and highest price a subscription has been charged at (0 = not
-- known yet; the typical amount stands in). A merchant with a subscription
-- can also sell other things: only charges in this range are the plan, so
-- the rest aren't put under Subscriptions just because of who charged them.
-- The range only widens, so old charges stay the plan's after a price change.
ALTER TABLE recurring ADD COLUMN amount_low INTEGER NOT NULL DEFAULT 0;
ALTER TABLE recurring ADD COLUMN amount_high INTEGER NOT NULL DEFAULT 0;
