package ledger

import (
	"context"
	"time"

	"tuxa.ge/finance/internal/recurring"
	"tuxa.ge/finance/internal/store"
)

// Which charges at a merchant count as its subscription depends on the
// confirmed plans (categorize: only the plan's charges go under
// Subscriptions), so a change to them re-runs categorization.

// DetectSubscriptions refreshes the recurring charges from the ledger and
// re-categorizes if a confirmed plan's price moved.
func DetectSubscriptions(ctx context.Context, db *store.DB, now time.Time) (recurring.Result, error) {
	res, err := recurring.Detect(ctx, db, now)
	if err != nil || !res.PlansChanged {
		return res, err
	}
	_, err = Recategorize(ctx, db)
	return res, err
}

// SetSubscriptionStatus confirms, dismisses or restores a recurring charge
// and re-categorizes the merchant's charges to match.
func SetSubscriptionStatus(ctx context.Context, db *store.DB, id int64, status string) error {
	before, err := store.GetRecurring(ctx, db, id)
	if err != nil {
		return err
	}
	if err := store.SetRecurringStatus(ctx, db, id, status); err != nil {
		return err
	}
	if (before.Status == store.RecurringConfirmed) == (status == store.RecurringConfirmed) {
		return nil // still (not) a plan: nothing to re-sort
	}
	_, err = Recategorize(ctx, db)
	return err
}
