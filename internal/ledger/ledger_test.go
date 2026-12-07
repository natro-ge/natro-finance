package ledger

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func mustParse(t *testing.T, sheets []parse.Sheet) *parse.Statement {
	t.Helper()
	st, err := parse.ParseSheets(sheets, "fixture.xlsx", "")
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func categoryOf(t *testing.T, db *store.DB, where string, args ...any) string {
	t.Helper()
	var name sql.NullString
	err := db.QueryRow(`SELECT c.name FROM transactions t LEFT JOIN categories c ON c.id = t.category_id WHERE `+where, args...).Scan(&name)
	if err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	return name.String
}

func TestImportCategorizeAndDedupe(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)

	res, err := Import(ctx, db, mustParse(t, parse.FixtureTBC()))
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 9 || res.Duplicates != 0 || res.AccountsCreated != 1 || res.Uncategorized != 0 {
		t.Fatalf("first import: %+v", res)
	}

	want := map[string]string{
		"T1": "Groceries", "T2": "Taxi", "T3": "Subscriptions", "T4": "Cash withdrawals",
		"T5": store.CatTransfersOut, "T6": "Income: Salary", "T7": "Fees & Interest", "T8": "Income: Other",
		"T9": store.CatInternal,
	}
	for ref, cat := range want {
		if got := categoryOf(t, db, `t.statement_ref = ?`, ref); got != cat {
			t.Errorf("%s category = %q, want %q", ref, got, cat)
		}
	}

	var raw int
	db.QueryRow(`SELECT COUNT(*) FROM raw_events WHERE source = 'tbc_xlsx'`).Scan(&raw)
	if raw != 9 {
		t.Errorf("raw_events = %d", raw)
	}
	var bal int64
	db.QueryRow(`SELECT balance_minor FROM balance_snapshots`).Scan(&bal)
	if bal != 360940 {
		t.Errorf("closing balance snapshot = %d", bal)
	}

	// Importing the same file again changes nothing.
	res, err = Import(ctx, db, mustParse(t, parse.FixtureTBC()))
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 0 || res.Duplicates != 9 {
		t.Fatalf("re-import: %+v", res)
	}
	db.QueryRow(`SELECT COUNT(*) FROM raw_events`).Scan(&raw)
	if raw != 9 {
		t.Errorf("raw_events after re-import = %d", raw)
	}
	// The account holder printed on the statement became an owner name.
	if names, _ := store.OwnerNames(ctx, db); len(names) != 2 {
		t.Errorf("owner names learned = %d", len(names))
	}
}

func TestIdenticalRowsBothKept(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	sheets := []parse.Sheet{{Name: "S", Rows: [][]string{
		{"Bank of Georgia GE60BG0000000123456789 GEL"},
		{"Date", "Description", "Amount"},
		{"12.09.2026", "Payment - COFFEE LAB", "-2.50"},
		{"12.09.2026", "Payment - COFFEE LAB", "-2.50"},
	}}}
	res, err := Import(ctx, db, mustParse(t, sheets))
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 2 {
		t.Fatalf("identical rows: %+v", res)
	}
	res, _ = Import(ctx, db, mustParse(t, sheets))
	if res.New != 0 || res.Duplicates != 2 {
		t.Fatalf("re-import identical rows: %+v", res)
	}
}

func TestOwnTransfersAndFX(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	if _, err := Import(ctx, db, mustParse(t, parse.FixtureTBC())); err != nil {
		t.Fatal(err)
	}
	res, err := Import(ctx, db, mustParse(t, parse.FixtureBOG()))
	if err != nil {
		t.Fatal(err)
	}
	if res.InternalMarked != 4 { // TBC→BoG card transfer (2 sides) + BoG auto-conversion (2 legs)
		t.Errorf("internal marked = %d", res.InternalMarked)
	}

	var outID, inID, outPair, inPair int64
	db.QueryRow(`SELECT id, transfer_pair_id FROM transactions WHERE statement_ref = 'T5'`).Scan(&outID, &outPair)
	db.QueryRow(`SELECT id, transfer_pair_id FROM transactions WHERE amount_minor = 20000`).Scan(&inID, &inPair)
	if outPair != inID || inPair != outID {
		t.Errorf("pair: out %d→%d, in %d→%d", outID, outPair, inID, inPair)
	}
	if got := categoryOf(t, db, `t.id = ?`, outID); got != store.CatInternal {
		t.Errorf("transfer category = %q", got)
	}
	if got := categoryOf(t, db, `t.type = 'fx_exchange'`); got != store.CatInternal {
		t.Errorf("fx category = %q", got)
	}
	// Salary is a transfer_in from someone else: not internal.
	var internal bool
	db.QueryRow(`SELECT is_internal_transfer FROM transactions WHERE statement_ref = 'T6'`).Scan(&internal)
	if internal {
		t.Error("salary marked internal")
	}

	// The user says the pair isn't internal after all: both sides revert and stay that way.
	if err := SetInternal(ctx, db, outID, false); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE is_internal_transfer = 1`).Scan(&n)
	if n != 3 {
		t.Errorf("internal after unmark = %d, want 3 (the conversions)", n)
	}
	if got := categoryOf(t, db, `t.id = ?`, inID); got != "Income: Other" {
		t.Errorf("unmarked inflow category = %q", got)
	}
	if _, err := DetectTransfers(ctx, db, res.PeriodFrom, res.PeriodTo); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE is_internal_transfer = 1`).Scan(&n)
	if n != 3 {
		t.Errorf("detection overrode the user: internal = %d", n)
	}
}

func TestDifferentCounterpartyNotPaired(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	tbc := []parse.Sheet{{Name: "S", Rows: [][]string{
		{"GE29TB7894545082100008GEL"},
		{"Date", "Description", "Amount", "Partner's account"},
		{"10.09.2026", "Transfer to friend", "-50.00", "GE22TB0000000000009999"},
	}}}
	bog := []parse.Sheet{{Name: "S", Rows: [][]string{
		{"GE60BG0000000123456789GEL"},
		{"Date", "Description", "Amount"},
		{"10.09.2026", "Transfer from someone", "50.00"},
	}}}
	Import(ctx, db, mustParse(t, tbc))
	res, err := Import(ctx, db, mustParse(t, bog))
	if err != nil {
		t.Fatal(err)
	}
	if res.InternalMarked != 0 {
		t.Errorf("paired a transfer to a third party: %+v", res)
	}
}

func TestOwnerNameMarksOneSidedTransfer(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	store.SetSetting(ctx, db, store.SettingOwnerNames, "Giorgi Example, გიორგი")
	sheets := []parse.Sheet{{Name: "S", Rows: [][]string{
		{"GE29TB7894545082100008GEL"},
		{"Date", "Description", "Amount", "Beneficiary"},
		{"10.09.2026", "Transfer", "-70.00", "GIORGI EXAMPLE"},
	}}}
	res, err := Import(ctx, db, mustParse(t, sheets))
	if err != nil {
		t.Fatal(err)
	}
	if res.InternalMarked != 1 {
		t.Errorf("owner-name transfer not internal: %+v", res)
	}
}

// Salary paid into the owner's account at another bank and moved in.
func TestSalaryAccount(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	sheets := []parse.Sheet{
		{Name: "დეტალები", Rows: [][]string{
			{"ანგარიშის მფლობელი:", "", "გიორგი ექსამპლე"},
			{"ანგარიშის ნომერი:", "", "GE60BG0000000123456789"},
		}},
		{Name: "ტრანზაქციები", Rows: [][]string{
			{"თარიღი", "დანიშნულება", "", "GEL"},
			{"01/10/2026", "ჩარიცხვა - თანხა: GEL783.00; გადმომრიცხავი: გიორგი ექსამპლე; ანგარიში: GE33LB0000000000004000 GEL; ბანკი: Liberty Bank; დანიშნულება: პირადი გადარიცხვა", "", "783"},
		}},
	}
	if _, err := Import(ctx, db, mustParse(t, sheets)); err != nil {
		t.Fatal(err)
	}
	salaryTx := func() store.Transaction {
		t.Helper()
		txs, err := store.QueryTransactions(ctx, db, `amount_minor = 78300`)
		if err != nil || len(txs) != 1 {
			t.Fatalf("lookup: %v %d", err, len(txs))
		}
		return txs[0]
	}
	if tx := salaryTx(); !tx.IsInternalTransfer {
		t.Fatalf("own-name inflow should start as an own transfer: %+v", tx)
	}
	accs, _ := store.OwnInflowAccounts(ctx, db)
	if len(accs) != 1 || accs[0].IBAN != "GE••LB••••4000" || accs[0].Bank != "Liberty Bank" {
		t.Fatalf("inflow accounts = %+v", accs)
	}

	store.SetSetting(ctx, db, store.SettingSalaryAccounts, "GE••LB••••4000")
	if n, err := ApplySalaryAccounts(ctx, db); err != nil || n != 1 {
		t.Fatalf("apply = %d, %v", n, err)
	}
	tx := salaryTx()
	if tx.IsInternalTransfer || tx.Type != store.TypeSalary || categoryOf(t, db, `t.id = ?`, tx.ID) != store.CatSalary {
		t.Errorf("after marking salary: %+v", tx)
	}
	// Detection doesn't take it back.
	if _, err := DetectTransfers(ctx, db, tx0(), tx1()); err != nil {
		t.Fatal(err)
	}
	if salaryTx().IsInternalTransfer {
		t.Error("transfer detection re-marked salary as internal")
	}

	store.SetSetting(ctx, db, store.SettingSalaryAccounts, "")
	ApplySalaryAccounts(ctx, db)
	if tx := salaryTx(); !tx.IsInternalTransfer || tx.Type != store.TypeTransferIn {
		t.Errorf("after unmarking: %+v", tx)
	}
}

// A TBC card-to-card transfer seen by SMS, and its arrival on BoG "from card
// ***1234": both become one own transfer.
// Google Wallet names the card, not its digits: the account comes from the
// same payment seen by the bank, and is remembered for later payments.
func TestWalletCardByName(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	for _, sheets := range [][]parse.Sheet{parse.FixtureTBC(), parse.FixtureBOG()} {
		if _, err := Import(ctx, db, mustParse(t, sheets)); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 1, 20, 0, 0, 0, store.Tbilisi)
	push, err := AddRealtime(ctx, db, &parse.Event{Source: "bog_push", At: at, Amount: -255, Currency: "GEL",
		Type: store.TypePurchase, Merchant: "CAFE", AccountIBAN: "GE••BG••••6789"})
	if err != nil {
		t.Fatal(err)
	}
	wallet, err := AddRealtime(ctx, db, &parse.Event{Source: "gwallet", At: at.Add(-30 * time.Second), Amount: -255,
		Currency: "GEL", Type: store.TypePurchase, Merchant: "Cafe", CardName: "Student Card"})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := store.GetTransaction(ctx, db, push.TxID)
	if wallet.Created || wallet.TxID != push.TxID || p.Sources != store.SourceBOGPush|store.SourceGWallet {
		t.Fatalf("wallet + push = %+v, tx %+v", wallet, p)
	}
	// Later, the wallet comes first: the remembered account.
	later, err := AddRealtime(ctx, db, &parse.Event{Source: "gwallet", At: at.Add(time.Hour), Amount: -400,
		Currency: "GEL", Type: store.TypePurchase, Merchant: "Bakery", CardName: "Student Card"})
	if err != nil {
		t.Fatal(err)
	}
	l, _ := store.GetTransaction(ctx, db, later.TxID)
	if !later.Created || l.AccountID != p.AccountID {
		t.Fatalf("remembered account: %+v, tx %+v", later, l)
	}
	// The bank's message after it joins it.
	sms, err := AddRealtime(ctx, db, &parse.Event{Source: "bog_push", At: at.Add(time.Hour + 20*time.Second), Amount: -400,
		Currency: "GEL", Type: store.TypePurchase, Merchant: "BAKERY", AccountIBAN: "GE••BG••••6789"})
	if err != nil || sms.Created || sms.TxID != later.TxID {
		t.Fatalf("push after wallet = %+v, %v", sms, err)
	}
	// An unknown card name is booked on a guessed account right away…
	other, err := AddRealtime(ctx, db, &parse.Event{Source: "gwallet", At: at.Add(2 * time.Hour), Amount: -100,
		Currency: "GEL", Type: store.TypePurchase, CardName: "Other Card"})
	if err != nil || !other.Created {
		t.Fatalf("unknown card: %+v, %v", other, err)
	}
	// …and the bank's own message for it, naming another account, moves it
	// there instead of booking the payment twice.
	var tbc int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM accounts WHERE bank = 'TBC' AND currency = 'GEL'`).Scan(&tbc); err != nil {
		t.Fatal(err)
	}
	if o, _ := store.GetTransaction(ctx, db, other.TxID); o.AccountID == tbc {
		if err := db.QueryRowContext(ctx, `SELECT id FROM accounts WHERE bank = 'BOG' AND currency = 'GEL'`).Scan(&tbc); err != nil {
			t.Fatal(err) // the guess was TBC: let BoG's message claim it instead
		}
	}
	var iban, bank string
	db.QueryRowContext(ctx, `SELECT iban_masked, bank FROM accounts WHERE id = ?`, tbc).Scan(&iban, &bank)
	src := map[string]string{"TBC": "tbc_sms", "BOG": "bog_push"}[bank]
	claim, err := AddRealtime(ctx, db, &parse.Event{Source: src, At: at.Add(2*time.Hour + 30*time.Second), Amount: -100,
		Currency: "GEL", Type: store.TypePurchase, AccountIBAN: iban})
	if err != nil || claim.Created || claim.TxID != other.TxID {
		t.Fatalf("bank message after a guessed wallet capture = %+v, %v", claim, err)
	}
	if o, _ := store.GetTransaction(ctx, db, other.TxID); o.AccountID != tbc {
		t.Errorf("moved to account %d, want %d", o.AccountID, tbc)
	}
}

func TestUnknownCardGuessesAccount(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	if _, err := Import(ctx, db, mustParse(t, parse.FixtureBOG())); err != nil {
		t.Fatal(err)
	}
	// A card no statement has shown: booked on the bank's GEL account, pending.
	res, err := AddRealtime(ctx, db, &parse.Event{Source: "bog_sms", At: time.Date(2026, 12, 6, 12, 0, 0, 0, store.Tbilisi),
		Amount: -1234, Currency: "GEL", Type: store.TypePurchase, Merchant: "SHOP", CardLast4: "9999"})
	if err != nil || !res.Created {
		t.Fatalf("unknown card = %+v, %v", res, err)
	}
	tx, _ := store.GetTransaction(ctx, db, res.TxID)
	var bank, ccy string
	db.QueryRowContext(ctx, `SELECT bank, currency FROM accounts WHERE id = ?`, tx.AccountID).Scan(&bank, &ccy)
	if bank != "BOG" || ccy != "GEL" || tx.Status != store.StatusPending {
		t.Errorf("booked on %s %s as %s", bank, ccy, tx.Status)
	}
	// A bank with no account at all still can't be booked.
	if _, err := AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: time.Date(2026, 12, 6, 13, 0, 0, 0, store.Tbilisi),
		Amount: -100, Currency: "GEL", Type: store.TypePurchase, CardLast4: "1111"}); !errors.Is(err, ErrUnknownAccount) {
		t.Errorf("no TBC account: %v", err)
	}
}

func TestRealtimeOwnCardTransfer(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	for _, sheets := range [][]parse.Sheet{parse.FixtureTBC(), parse.FixtureBOG()} {
		if _, err := Import(ctx, db, mustParse(t, sheets)); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 10, 14, 13, 0, 0, 0, store.Tbilisi)
	out, err := AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: at, Amount: -3000, Currency: "GEL",
		Type: store.TypeTransferOut, Counterparty: "JSC BOG P2P TRANSFER", CardLast4: "1234"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := AddRealtime(ctx, db, &parse.Event{Source: "bog_sms", At: at.Add(time.Minute), Amount: 3000, Currency: "GEL",
		Type: store.TypeTransferIn, CounterpartyCard: "1234", AccountIBAN: "GE••BG••••6789"})
	if err != nil {
		t.Fatal(err)
	}
	o, _ := store.GetTransaction(ctx, db, out.TxID)
	i, _ := store.GetTransaction(ctx, db, in.TxID)
	if !o.IsInternalTransfer || !i.IsInternalTransfer || o.TransferPairID.Int64 != i.ID {
		t.Errorf("not paired: out internal=%v pair=%v, in internal=%v counterparty_account=%q",
			o.IsInternalTransfer, o.TransferPairID, i.IsInternalTransfer, i.CounterpartyAccount)
	}
}

func tx0() time.Time { return time.Date(2026, 9, 1, 0, 0, 0, 0, store.Tbilisi) }
func tx1() time.Time { return time.Date(2026, 10, 31, 0, 0, 0, 0, store.Tbilisi) }

func TestReconcilePending(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	accID, _, err := store.EnsureAccount(ctx, db, "TBC", "GE••TB••••0008", "GEL")
	if err != nil {
		t.Fatal(err)
	}
	pending := []store.Transaction{
		{AccountID: accID, OccurredAt: "2026-09-01T14:32:10", AmountMinor: -3450, Currency: "GEL",
			Type: store.TypePurchase, MerchantRaw: "NIKORA 123", Status: store.StatusPending, Sources: store.SourceTBCSMS},
		// Foreign purchase seen by SMS in USD.
		{AccountID: accID, OccurredAt: "2026-09-02T22:01:00", AmountMinor: -1549, Currency: "USD",
			Type: store.TypePurchase, MerchantRaw: "NETFLIX.COM", Status: store.StatusPending, Sources: store.SourceTBCSMS},
		// A hold that never posted.
		{AccountID: accID, OccurredAt: "2026-09-04T10:00:00", AmountMinor: -500, Currency: "GEL",
			Type: store.TypePurchase, MerchantRaw: "HOTEL X", Status: store.StatusPending, Sources: store.SourceTBCSMS},
	}
	for i := range pending {
		if err := store.InsertTransaction(ctx, db, &pending[i]); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Import(ctx, db, mustParse(t, parse.FixtureTBC()))
	if err != nil {
		t.Fatal(err)
	}
	if res.Matched != 2 || res.New != 7 || res.StalePending != 1 {
		t.Fatalf("reconcile: %+v", res)
	}
	got, err := store.GetTransaction(ctx, db, pending[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.StatusConfirmed || got.Sources != store.SourceTBCSMS|store.SourceStatement || !got.StatementRef.Valid {
		t.Errorf("matched tx = %+v", got)
	}
	usd, _ := store.GetTransaction(ctx, db, pending[1].ID)
	if usd.Currency != "GEL" || usd.AmountMinor != -4210 || usd.OriginalAmountMinor.Int64 != 1549 {
		t.Errorf("foreign tx not updated to final GEL amount: %+v", usd)
	}
	hold, _ := store.GetTransaction(ctx, db, pending[2].ID)
	if hold.Status != store.StatusNotInStatement {
		t.Errorf("hold status = %s", hold.Status)
	}
}

// An SMS that arrives after its statement was imported is that statement's
// row, not a new purchase; one that the statement doesn't have stays new.
func TestCaptureAfterStatement(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	if _, err := Import(ctx, db, mustParse(t, parse.FixtureTBC())); err != nil {
		t.Fatal(err)
	}
	var before int
	db.QueryRow(`SELECT COUNT(*) FROM transactions`).Scan(&before)
	iban := "GE••TB••••0008"
	at := time.Date(2026, 9, 1, 14, 32, 10, 0, store.Tbilisi)
	res, err := AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: at, Amount: -3450, Currency: "GEL",
		Merchant: "NIKORA 123", AccountIBAN: iban, Type: store.TypePurchase})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetTransaction(ctx, db, res.TxID)
	if res.Created || got.Sources != store.SourceStatement|store.SourceTBCSMS || got.Status != store.StatusConfirmed {
		t.Fatalf("late SMS = %+v, tx %+v", res, got)
	}
	// The same purchase again from the same source is a second purchase.
	again, err := AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: at.Add(time.Hour), Amount: -3450, Currency: "GEL",
		Merchant: "NIKORA 123", AccountIBAN: iban, Type: store.TypePurchase})
	if err != nil || !again.Created {
		t.Fatalf("second SMS = %+v, %v", again, err)
	}

	// Captures booked as new before this fix are folded in by the repair.
	db2 := openDB(t)
	if _, err := Import(ctx, db2, mustParse(t, parse.FixtureTBC())); err != nil {
		t.Fatal(err)
	}
	var accID int64
	db2.QueryRow(`SELECT id FROM accounts WHERE iban_masked = ? AND currency = 'GEL'`, iban).Scan(&accID)
	dupe := store.Transaction{AccountID: accID, OccurredAt: "2026-09-01T14:32:10", AmountMinor: -3450, Currency: "GEL",
		Type: store.TypePurchase, MerchantRaw: "NIKORA 123", Status: store.StatusPending, Sources: store.SourceTBCSMS}
	other := store.Transaction{AccountID: accID, OccurredAt: "2026-09-04T10:00:00", AmountMinor: -777, Currency: "GEL",
		Type: store.TypePurchase, MerchantRaw: "HOTEL X", Status: store.StatusPending, Sources: store.SourceTBCSMS}
	for _, tr := range []*store.Transaction{&dupe, &other} {
		if err := store.InsertTransaction(ctx, db2, tr); err != nil {
			t.Fatal(err)
		}
	}
	db2.Exec(`INSERT INTO raw_events (client_event_id, received_at, source, body, parse_status, transaction_id)
		VALUES ('sms:x', '2026-09-01T14:32:10', 'tbc_sms', 'x', 'parsed', ?)`, dupe.ID)
	// The duplicate is folded in; the hold the statement (to 30 Sep) is well
	// past without having it is not in the statement.
	n, err := RepairLateCaptures(ctx, db2)
	if err != nil || n != 2 {
		t.Fatalf("repair = %d, %v", n, err)
	}
	if o, _ := store.GetTransaction(ctx, db2, other.ID); o.Status != store.StatusNotInStatement {
		t.Errorf("old hold = %s", o.Status)
	}
	if _, err := store.GetTransaction(ctx, db2, dupe.ID); err == nil {
		t.Error("duplicate capture still there")
	}
	if _, err := store.GetTransaction(ctx, db2, other.ID); err != nil {
		t.Error("a capture the statement doesn't have was removed")
	}
	var linked int64
	db2.QueryRow(`SELECT transaction_id FROM raw_events WHERE client_event_id = 'sms:x'`).Scan(&linked)
	if row, _ := store.GetTransaction(ctx, db2, linked); row.Sources != store.SourceStatement|store.SourceTBCSMS {
		t.Errorf("raw event points at %d: %+v", linked, row)
	}
	if n, _ := RepairLateCaptures(ctx, db2); n != 0 {
		t.Errorf("second repair folded %d", n)
	}

	// One arriving now is marked the same way straight away.
	hold, err := AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: at, Amount: -4321, Currency: "GEL",
		Merchant: "HOTEL", AccountIBAN: iban, Type: store.TypePurchase})
	if err != nil {
		t.Fatal(err)
	}
	if h, _ := store.GetTransaction(ctx, db, hold.TxID); h.Status != store.StatusNotInStatement {
		t.Errorf("late reversed hold = %s", h.Status)
	}
}

func TestRecategorizeAfterUserRule(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	if _, err := Import(ctx, db, mustParse(t, parse.FixtureTBC())); err != nil {
		t.Fatal(err)
	}
	gifts, _ := store.CategoryIDByName(ctx, db, "Gifts")
	store.UpsertRule(ctx, db, store.Rule{Field: "merchant", MatchType: "contains", Pattern: "NIKORA", CategoryID: gifts, Origin: "user"})
	n, err := Recategorize(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("changed = %d", n)
	}
	if got := categoryOf(t, db, `t.statement_ref = 'T1'`); got != "Gifts" {
		t.Errorf("category = %q", got)
	}
}
