package ledger

import (
	"context"
	"database/sql"
	"strconv"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/store"
)

const settingNormalizeVersion = "merchant_normalize_version"

// RenormalizeMerchants re-links every transaction to its merchant after
// categorize.Normalize changed (e.g. "SPOTIFY P3968D44E" and "SPOTIFY AB" are
// now both "SPOTIFY"). Categories carry over to the new names, the owner's
// merchant rules and recurring charges follow, unused old names are removed,
// and categories are re-run. It runs once per normalization version and
// returns how many transactions moved.
func RenormalizeMerchants(ctx context.Context, db *store.DB) (int, error) {
	want := strconv.Itoa(categorize.NormalizeVersion)
	if v, err := store.Setting(ctx, db, settingNormalizeVersion); err != nil || v == want {
		return 0, err
	}
	moved := 0
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		type merchant struct {
			id        int64
			cat, ai   sql.NullInt64
			confirmed bool
		}
		old := map[int64]merchant{}
		rows, err := tx.QueryContext(ctx, `SELECT id, category_id, ai_suggested_category_id, confirmed FROM merchants`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m merchant
			if err := rows.Scan(&m.id, &m.cat, &m.ai, &m.confirmed); err != nil {
				rows.Close()
				return err
			}
			old[m.id] = m
		}
		rows.Close()

		type link struct {
			id, merchant int64
			raw          string
		}
		var links []link
		rows, err = tx.QueryContext(ctx, `SELECT id, COALESCE(merchant_id, 0), merchant_raw FROM transactions WHERE merchant_raw != ''`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var l link
			if err := rows.Scan(&l.id, &l.merchant, &l.raw); err != nil {
				rows.Close()
				return err
			}
			links = append(links, l)
		}
		rows.Close()

		renamed := map[int64]int64{} // old merchant id → new
		for _, l := range links {
			m, err := store.EnsureMerchant(ctx, tx, categorize.Normalize(l.raw))
			if err != nil {
				return err
			}
			if m.ID == l.merchant {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE transactions SET merchant_id = ? WHERE id = ?`, m.ID, l.id); err != nil {
				return err
			}
			moved++
			if l.merchant == 0 {
				continue
			}
			renamed[l.merchant] = m.ID
			// The new name inherits what was known about the old one.
			if o := old[l.merchant]; !m.CategoryID.Valid && o.cat.Valid {
				if err := store.SetMerchantCategory(ctx, tx, m.ID, o.cat.Int64, o.confirmed); err != nil {
					return err
				}
				m.CategoryID = o.cat
			}
			if o := old[l.merchant]; !m.AICategoryID.Valid && o.ai.Valid {
				if _, err := tx.ExecContext(ctx, `UPDATE merchants SET ai_suggested_category_id = ? WHERE id = ? AND ai_suggested_category_id IS NULL`,
					o.ai.Int64, m.ID); err != nil {
					return err
				}
			}
		}
		for from, to := range renamed {
			if _, err := tx.ExecContext(ctx, `UPDATE recurring SET merchant_id = ?, match_key = ? WHERE merchant_id = ?`,
				to, "m:"+strconv.FormatInt(to, 10), from); err != nil {
				return err
			}
		}

		// Merchant rules name a normalized merchant: rename them too.
		rules, err := store.Rules(ctx, tx)
		if err != nil {
			return err
		}
		for _, r := range rules {
			if r.Field != "merchant" || r.MatchType != "equals" {
				continue
			}
			if p := categorize.Normalize(r.Pattern); p != r.Pattern && p != "" {
				if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE rules SET pattern = ? WHERE id = ?`, p, r.ID); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM merchants
			WHERE id NOT IN (SELECT merchant_id FROM transactions WHERE merchant_id IS NOT NULL)
			  AND id NOT IN (SELECT merchant_id FROM recurring WHERE merchant_id IS NOT NULL)`); err != nil {
			return err
		}
		return store.SetSetting(ctx, tx, settingNormalizeVersion, want)
	})
	if err != nil {
		return 0, err
	}
	if moved > 0 {
		_, err = Recategorize(ctx, db)
	}
	return moved, err
}
