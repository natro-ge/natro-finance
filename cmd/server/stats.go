package main

import (
	"context"
	"fmt"

	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
)

// statsCmd prints categorization coverage and what's left to categorize.
// Merchants are listed (people's names in them are masked); transfer
// counterparties are only counted.
func statsCmd(ctx context.Context, db *store.DB) error {
	cov, err := store.GetCoverage(ctx, db)
	if err != nil {
		return err
	}
	fmt.Printf("transactions (excl. internal): %d\n", cov.Total)
	fmt.Printf("auto-categorized:              %d%% (%d), %d set by you\n", cov.Percent(), cov.Categorized, cov.ByUser)
	fmt.Printf("uncategorized:                 %d\n", cov.Uncategorized)
	fmt.Printf("internal transfers/exchanges:  %d\n", cov.Internal)
	fmt.Printf("without a GEL amount:          %d\n", cov.Unconverted)

	rows, err := db.QueryContext(ctx, `SELECT t.type, COUNT(*), -SUM(COALESCE(t.amount_gel_minor, 0))
		FROM transactions t WHERE t.category_id IS NULL AND t.is_internal_transfer = 0
		GROUP BY t.type ORDER BY 2 DESC`)
	if err != nil {
		return err
	}
	fmt.Println("\nuncategorized by type:")
	for rows.Next() {
		var typ string
		var n int
		var amt int64
		if err := rows.Scan(&typ, &n, &amt); err != nil {
			rows.Close()
			return err
		}
		fmt.Printf("  %-14s %4d  %s\n", typ, n, money.FormatCurrency(amt, "GEL"))
	}
	rows.Close()

	owners, err := store.OwnerNames(ctx, db)
	if err != nil {
		return err
	}
	names := mask.NewNames()
	for _, o := range owners {
		names.AddOwner(o)
	}
	rows, err = db.QueryContext(ctx, `SELECT m.normalized_name, MAX(t.mcc), COUNT(*), -SUM(COALESCE(t.amount_gel_minor, 0))
		FROM transactions t JOIN merchants m ON m.id = t.merchant_id
		WHERE t.category_id IS NULL AND t.is_internal_transfer = 0
		GROUP BY m.id ORDER BY 3 DESC, 4 DESC LIMIT 40`)
	if err != nil {
		return err
	}
	defer rows.Close()
	fmt.Println("\nuncategorized merchants (busiest first):")
	for rows.Next() {
		var name, mcc string
		var n int
		var amt int64
		if err := rows.Scan(&name, &mcc, &n, &amt); err != nil {
			return err
		}
		names.LearnLabelled(name)
		fmt.Printf("  %-40s mcc %-4s %3d× %s\n", mask.Text(names.Replace(name)), mcc, n, money.FormatCurrency(amt, "GEL"))
	}
	return rows.Err()
}
