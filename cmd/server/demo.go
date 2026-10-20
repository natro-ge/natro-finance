package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"time"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// demoCmd fills a separate database with six months of made-up statements, so
// the dashboard can be explored before real exports exist. It refuses to touch
// an existing file.
func demoCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	dbPath := fs.String("db", "demo.db", "database file to create (must not exist)")
	fs.Parse(args)
	if _, err := os.Stat(*dbPath); err == nil {
		return fmt.Errorf("%s already exists; demo data only goes into a new file", *dbPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	store.SetSetting(ctx, db, store.SettingOwnerNames, "DEMO PERSON")

	now := time.Now().In(store.Tbilisi)
	start := store.MonthStart(now).AddDate(0, -5, 0)
	tbc, bog := demoSheets(start, now)
	for _, sheets := range [][]parse.Sheet{tbc, bog} {
		st, err := parse.ParseSheets(sheets, "demo.xlsx", "")
		if err != nil {
			return err
		}
		res, err := ledger.Import(ctx, db, st)
		if err != nil {
			return err
		}
		fmt.Printf("demo %s: %d transactions, %d internal\n", res.Bank, res.New, res.InternalMarked)
	}
	if err := demoTagsAndSplits(ctx, db, now); err != nil {
		return err
	}
	fmt.Printf("created %s — run: finance serve -db %s\n", *dbPath, *dbPath)
	return nil
}

// demoTagsAndSplits tags a weekend away last month and splits the biggest
// grocery bills, so those pages have something to show.
func demoTagsAndSplits(ctx context.Context, db *store.DB, now time.Time) error {
	last := store.MonthStart(now).AddDate(0, -1, 0)
	trip, _, err := store.ListTransactions(ctx, db, store.TxFilter{Kind: "spending",
		From: last.AddDate(0, 0, 9).Format(store.DateLayout), To: last.AddDate(0, 0, 11).Format(store.DateLayout)})
	if err != nil {
		return err
	}
	var ids []int64
	for _, t := range trip {
		ids = append(ids, t.ID)
	}
	if _, err := store.TagMany(ctx, db, ids, "Weekend in Kazbegi"); err != nil {
		return err
	}
	groceries, _ := store.CategoryIDByName(ctx, db, "Groceries")
	shopping, _ := store.CategoryIDByName(ctx, db, "Shopping")
	bills, _, err := store.ListTransactions(ctx, db, store.TxFilter{CategoryID: groceries, Kind: "spending", Limit: 40})
	if err != nil {
		return err
	}
	split := 0
	for _, t := range bills {
		if t.AmountMinor <= -6000 && split < 4 {
			if err := store.AddSplit(ctx, db, t.ID, shopping, -t.AmountMinor*3/10); err != nil {
				return err
			}
			split++
		}
	}
	fmt.Printf("demo: %d transactions tagged, %d grocery bills split\n", len(ids), split)
	return nil
}

func demoSheets(start, end time.Time) (tbc, bog []parse.Sheet) {
	r := rand.New(rand.NewPCG(42, 7))
	type row struct {
		at     time.Time
		desc   string
		amount int64
		party  string
		pacct  string
	}
	var tbcRows, bogRows []row
	amt := func(lo, hi int) int64 { return int64(lo*100 + r.IntN((hi-lo)*100+1)) }
	pick := func(xs ...string) string { return xs[r.IntN(len(xs))] }

	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		at := func(h int) time.Time {
			return d.Add(time.Duration(h)*time.Hour + time.Duration(r.IntN(59))*time.Minute)
		}
		if r.IntN(10) < 7 {
			tbcRows = append(tbcRows, row{at: at(18), desc: "POS - " + pick("NIKORA 123", "CARREFOUR 7", "SPAR 45", "ORI NABIJI 17", "AGROHUB") + ", TBILISI, GE", amount: -amt(8, 70)})
		}
		if r.IntN(10) < 4 {
			bogRows = append(bogRows, row{at: at(9), desc: "გადახდა - " + pick("COFFEE LAB", "STAMBA CAFE", "ENTREE 3", "MCDONALDS 2"), amount: -amt(4, 25)})
		}
		if r.IntN(10) < 3 {
			bogRows = append(bogRows, row{at: at(21), desc: "გადახდა - " + pick("GLOVO", "WOLT.COM"), amount: -amt(15, 45)})
		}
		if r.IntN(10) < 4 {
			tbcRows = append(tbcRows, row{at: at(8), desc: "Payment - Merchant: BOLT.EU/O/" + fmt.Sprint(r.IntN(1e9)), amount: -amt(4, 18)})
		}
		if r.IntN(14) == 0 {
			tbcRows = append(tbcRows, row{at: at(12), desc: "POS - " + pick("ROMPETROL", "GULF 12", "WISSOL"), amount: -amt(60, 120)})
		}
		if r.IntN(20) == 0 {
			bogRows = append(bogRows, row{at: at(15), desc: "გადახდა - " + pick("ZARA", "LC WAIKIKI", "ZOOMMER", "IKEA"), amount: -amt(40, 250)})
		}
		if r.IntN(25) == 0 {
			tbcRows = append(tbcRows, row{at: at(11), desc: "POS - " + pick("AVERSI", "PSP", "GPC"), amount: -amt(10, 60)})
		}
		if r.IntN(30) == 0 {
			tbcRows = append(tbcRows, row{at: at(13), desc: "POS - FURNITURE WORKSHOP KUTAISI", amount: -amt(80, 300)})
		}
		switch d.Day() {
		case 1:
			tbcRows = append(tbcRows, row{at: at(10), desc: "Transfer - rent", amount: -150000, party: "LANDLORD NAME", pacct: "GE22TB0000000000009999"})
		case 3:
			tbcRows = append(tbcRows, row{at: at(9), desc: "POS - NETFLIX.COM LOS GATOS US 15.49 USD", amount: -4100})
			tbcRows = append(tbcRows, row{at: at(9), desc: "POS - SPOTIFY STOCKHOLM SE 5.99 EUR", amount: -1800})
		case 5:
			tbcRows = append(tbcRows, row{at: at(10), desc: "Payment - MAGTI", amount: -4500})
			bogRows = append(bogRows, row{at: at(10), desc: "გადახდა - TELASI", amount: -amt(40, 90)})
		case 10:
			tbcRows = append(tbcRows, row{at: at(14), desc: "ATM withdrawal TBC ATM VAKE", amount: -20000})
		case 15:
			tbcRows = append(tbcRows, row{at: at(16), desc: "Transfer to own account", amount: -50000, party: "DEMO PERSON", pacct: "GE60BG0000000123456789"})
			bogRows = append(bogRows, row{at: at(17), desc: "გადარიცხვა - DEMO PERSON", amount: 50000})
		case 25:
			tbcRows = append(tbcRows, row{at: at(11), desc: "Salary", amount: 520000, party: "EMPLOYER LLC", pacct: "GE11TB0000000000000001"})
		case 28:
			tbcRows = append(tbcRows, row{at: at(23), desc: "Service fee", amount: -200})
		}
	}

	build := func(header [][]string, cols []string, rows []row, tbcStyle bool) []parse.Sheet {
		grid := append([][]string{}, header...)
		grid = append(grid, cols)
		bal := int64(250000)
		for _, x := range rows {
			bal += x.amount
			date := x.at.Format("02.01.2006 15:04")
			if tbcStyle {
				out, in := "", ""
				if x.amount < 0 {
					out = money.Decimal(-x.amount)
				} else {
					in = money.Decimal(x.amount)
				}
				grid = append(grid, []string{date, x.desc, "", out, in, money.Decimal(bal), x.party, x.pacct})
			} else {
				grid = append(grid, []string{date, x.desc, money.Decimal(x.amount), money.Decimal(bal)})
			}
		}
		return []parse.Sheet{{Name: "Demo", Rows: grid}}
	}
	sortRows := func(rs []row) {
		for i := 1; i < len(rs); i++ {
			for j := i; j > 0 && rs[j].at.Before(rs[j-1].at); j-- {
				rs[j], rs[j-1] = rs[j-1], rs[j]
			}
		}
	}
	sortRows(tbcRows)
	sortRows(bogRows)
	tbc = build([][]string{{"TBC Bank — DEMO DATA, NOT REAL"}, {"Account:", "GE29TB7894545082100008GEL"}, {}},
		[]string{"Date", "Description", "Additional information", "Paid Out", "Paid In", "Balance", "Partner's name", "Partner's account"},
		tbcRows, true)
	bog = build([][]string{{"საქართველოს ბანკი — DEMO DATA, NOT REAL"}, {"IBAN: GE60BG0000000123456789", "", "ვალუტა: GEL"}, {}},
		[]string{"თარიღი", "ოპერაციის შინაარსი", "თანხა", "ნაშთი"}, bogRows, false)
	return tbc, bog
}
