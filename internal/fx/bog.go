package fx

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"tuxa.ge/finance/internal/store"
)

// BOGURL is Bank of Georgia's public commercial-rate endpoint (current rate
// only, no history); tests point it at a fake server.
var BOGURL = "https://api.businessonline.ge/api/rates/commercial/"

// bogMaxAge is how old a stored BoG rate may be and still stand in for a
// day's: yesterday's commercial rate is far closer to what BoG charges than
// NBG's (e.g. just after midnight, before today's is fetched).
const bogMaxAge = 3

// bogAlways are fetched even before any payment in them.
var bogAlways = []string{"USD", "EUR", "GBP"}

// FetchBOG stores BoG's current buy and sell rate for ccy as today's. It
// returns false when BoG doesn't quote the currency.
func (c *Client) FetchBOG(ctx context.Context, ccy string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BOGURL+ccy, nil)
	if err != nil {
		return false, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return false, fmt.Errorf("BoG rates: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound:
		return false, nil
	case resp.StatusCode != http.StatusOK:
		return false, fmt.Errorf("BoG rates: HTTP %d", resp.StatusCode)
	}
	var r struct{ Buy, Sell float64 }
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return false, fmt.Errorf("BoG rates: %w", err)
	}
	if r.Buy <= 0 || r.Sell <= 0 {
		return false, nil
	}
	today := time.Now().In(store.Tbilisi).Format(store.DateLayout)
	_, err = c.DB.ExecContext(ctx, `INSERT OR REPLACE INTO bog_rates (date, currency, buy, sell) VALUES (?, ?, ?, ?)`,
		today, ccy, r.Buy, r.Sell)
	return err == nil, err
}

// RefreshBOG fetches BoG's current rates for the usual currencies and every
// foreign currency paid in from a BoG GEL account in the last 90 days.
func (c *Client) RefreshBOG(ctx context.Context) error {
	rows, err := c.DB.QueryContext(ctx, `SELECT DISTINCT t.currency FROM transactions t
		JOIN accounts a ON a.id = t.account_id
		WHERE a.bank = 'BOG' AND a.currency = 'GEL' AND t.currency != 'GEL'
		AND t.occurred_at >= date('now', '-90 days')`)
	if err != nil {
		return err
	}
	ccys := append([]string{}, bogAlways...)
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			rows.Close()
			return err
		}
		ccys = append(ccys, strings.ToUpper(c))
	}
	rows.Close()
	seen := map[string]bool{}
	var errs []error
	for _, ccy := range ccys {
		if seen[ccy] || ccy == "" {
			continue
		}
		seen[ccy] = true
		if _, err := c.FetchBOG(ctx, ccy); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// BOGRate is the stored BoG rate for converting minor units of ccy on date
// (YYYY-MM-DD) to GEL: sell for money out, buy for money in. It takes the
// newest rate on or up to bogMaxAge days before date; false when there's none.
func BOGRate(ctx context.Context, q store.Querier, ccy, date string, minor int64) (float64, bool, error) {
	day, err := time.Parse(store.DateLayout, date)
	if err != nil {
		return 0, false, err
	}
	oldest := day.AddDate(0, 0, -bogMaxAge).Format(store.DateLayout)
	var buy, sell float64
	err = q.QueryRowContext(ctx, `SELECT buy, sell FROM bog_rates WHERE currency = ? AND date <= ? AND date >= ?
		ORDER BY date DESC LIMIT 1`, ccy, date, oldest).Scan(&buy, &sell)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if minor > 0 {
		return buy, true, nil
	}
	return sell, true, nil
}

// ChargedAtBOG says whether a payment in ccy from the account is converted
// by Bank of Georgia: a foreign-currency payment from a BoG GEL account.
func ChargedAtBOG(ctx context.Context, q store.Querier, accountID int64, ccy string) (bool, error) {
	if ccy == "" || ccy == "GEL" {
		return false, nil
	}
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts WHERE id = ? AND bank = 'BOG' AND currency = 'GEL'`, accountID).Scan(&n)
	return n > 0, err
}
