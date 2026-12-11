// Package fx fetches the National Bank of Georgia's official daily rates and
// converts foreign-currency transactions to GEL.
package fx

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"time"

	"tuxa.ge/finance/internal/store"
)

// NBGURL is the official rates endpoint; tests point it at a fake server.
var NBGURL = "https://nbg.gov.ge/gw/api/ct/monetarypolicy/currencies/en/json/"

type nbgDay struct {
	Date       string `json:"date"`
	Currencies []struct {
		Code     string  `json:"code"`
		Quantity float64 `json:"quantity"`
		Rate     float64 `json:"rate"`
	} `json:"currencies"`
}

// ErrNoRate means NBG doesn't publish a rate for that currency.
var ErrNoRate = errors.New("no NBG rate")

// Client fetches and caches rates in the fx_rates table.
type Client struct {
	DB   *store.DB
	HTTP *http.Client
}

func New(db *store.DB) *Client {
	return &Client{DB: db, HTTP: &http.Client{Timeout: 15 * time.Second}}
}

// Rate returns GEL per one unit of currency on date (YYYY-MM-DD).
func (c *Client) Rate(ctx context.Context, date, currency string) (float64, error) {
	if currency == "GEL" {
		return 1, nil
	}
	var r float64
	err := c.DB.QueryRowContext(ctx, `SELECT rate_to_gel FROM fx_rates WHERE date = ? AND currency = ?`, date, currency).Scan(&r)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var have int
	if err := c.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM fx_rates WHERE date = ?`, date).Scan(&have); err != nil {
		return 0, err
	}
	if have > 0 { // day already fetched; NBG doesn't quote this currency
		return 0, fmt.Errorf("%w: %s on %s", ErrNoRate, currency, date)
	}
	if err := c.fetch(ctx, date); err != nil {
		return 0, err
	}
	err = c.DB.QueryRowContext(ctx, `SELECT rate_to_gel FROM fx_rates WHERE date = ? AND currency = ?`, date, currency).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: %s on %s", ErrNoRate, currency, date)
	}
	return r, err
}

// fetch downloads all rates for one day. NBG publishes the rate valid from
// each date, including weekends (they repeat Friday's).
func (c *Client) fetch(ctx context.Context, date string) error {
	u := NBGURL + "?date=" + url.QueryEscape(date)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("NBG rates: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("NBG rates: HTTP %d", resp.StatusCode)
	}
	var days []nbgDay
	if err := json.NewDecoder(resp.Body).Decode(&days); err != nil {
		return fmt.Errorf("NBG rates: %w", err)
	}
	return c.DB.InTx(ctx, func(tx *sql.Tx) error {
		for _, d := range days {
			for _, cur := range d.Currencies {
				if cur.Quantity <= 0 || cur.Rate <= 0 {
					continue
				}
				if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO fx_rates (date, currency, rate_to_gel) VALUES (?, ?, ?)`,
					date, cur.Code, cur.Rate/cur.Quantity); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// RunDaily stores each day's rates (for net worth in GEL), checking every
// hour until ctx ends. A day already stored costs nothing.
func (c *Client) RunDaily(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		today := time.Now().In(store.Tbilisi).Format(store.DateLayout)
		// BoG's own rates change during the day: keep today's current.
		if err := c.RefreshBOG(ctx); err != nil && ctx.Err() == nil {
			log.Printf("fx: BoG rates: %v", err)
		}
		if _, err := c.Rate(ctx, today, "USD"); err != nil && ctx.Err() == nil {
			log.Printf("fx: today's rates: %v", err)
		} else if _, err := c.FillMissing(ctx); err != nil && ctx.Err() == nil {
			// Captures and cash in other currencies get their GEL amount here.
			log.Printf("fx: converting: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ToGEL converts minor units at rate, rounding half away from zero.
func ToGEL(minor int64, rate float64) int64 {
	return int64(math.Round(float64(minor) * rate))
}

// FillMissing sets amount_gel_minor on transactions that don't have it yet.
// A foreign payment from a BoG GEL card converts at BoG's own rate when one
// is stored (see BOGRate), the rest at NBG's. NBG rates are fetched at most
// once per day. It returns how many were converted; a network failure stops
// early but keeps what was done. Currencies NBG doesn't quote are skipped.
func (c *Client) FillMissing(ctx context.Context) (int, error) {
	rows, err := c.DB.QueryContext(ctx, `SELECT id, account_id, substr(occurred_at, 1, 10), currency, amount_minor FROM transactions
		WHERE amount_gel_minor IS NULL ORDER BY occurred_at`)
	if err != nil {
		return 0, err
	}
	type item struct {
		id     int64
		acc    int64
		date   string
		ccy    string
		amount int64
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.acc, &it.date, &it.ccy, &it.amount); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	rows.Close()

	today := time.Now().In(store.Tbilisi).Format(store.DateLayout)
	n := 0
	for _, it := range items {
		date := it.date
		if date > today {
			date = today
		}
		rate, err := c.cardRate(ctx, it.acc, date, today, it.ccy, it.amount)
		if errors.Is(err, ErrNoRate) {
			continue
		}
		if err != nil {
			return n, err
		}
		if _, err := c.DB.ExecContext(ctx, `UPDATE transactions SET amount_gel_minor = ?, fx_rate = ? WHERE id = ?`,
			ToGEL(it.amount, rate), rate, it.id); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// cardRate is the rate a transaction on the account converts at: BoG's for a
// foreign payment from a BoG GEL card (fetching today's if it's today's and
// none is stored), else NBG's. A failed BoG fetch falls back to NBG.
func (c *Client) cardRate(ctx context.Context, acc int64, date, today, ccy string, minor int64) (float64, error) {
	bog, err := ChargedAtBOG(ctx, c.DB, acc, ccy)
	if err != nil {
		return 0, err
	}
	if bog {
		r, ok, err := BOGRate(ctx, c.DB, ccy, date, minor)
		if err != nil {
			return 0, err
		}
		if !ok && date == today {
			if fetched, ferr := c.FetchBOG(ctx, ccy); ferr != nil {
				log.Printf("fx: %v", ferr)
			} else if fetched {
				if r, ok, err = BOGRate(ctx, c.DB, ccy, date, minor); err != nil {
					return 0, err
				}
			}
		}
		if ok {
			return r, nil
		}
	}
	return c.Rate(ctx, date, ccy)
}
