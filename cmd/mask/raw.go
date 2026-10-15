package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// bankWords stay readable even when a merchant's name contains them.
var bankWords = map[string]bool{
	"GEL": true, "USD": true, "EUR": true, "GBP": true, "CARD": true, "PAYMENT": true, "PURCHASE": true, "BANK": true,
	"TRANSFER": true, "BALANCE": true, "AMOUNT": true, "ATM": true, "CASH": true, "PAY": true, "GOOGLE": true, "WALLET": true,
}

// rawInspect prints the templates of the phone captures kept in a
// database's raw log (sources, comma-separated; default the app
// notifications). The database is opened read-only and never migrated, so
// it's safe on the live server. Names of people and merchants are hidden.
func rawInspect(dbPath, sources string, minWords int) error {
	out, err := rawTemplates(dbPath, sources, minWords)
	if err != nil {
		return err
	}
	_, err = os.Stdout.WriteString(out)
	return err
}

func rawTemplates(dbPath, sources string, minWords int) (string, error) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer db.Close()

	people := map[string]bool{}
	addPeople(ctx, db, people)
	hidden := map[string]bool{}
	rows, err := db.QueryContext(ctx, `SELECT normalized_name FROM merchants`)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var name string
		rows.Scan(&name)
		for _, w := range strings.Fields(textutil.Fold(name)) {
			if len([]rune(w)) >= 3 && !bankWords[w] {
				hidden[w] = true
			}
		}
	}
	rows.Close()

	list := strings.Split(sources, ",")
	args := make([]any, len(list))
	for i, s := range list {
		args[i] = strings.TrimSpace(s)
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(list)), ", ")
	rows, err = db.QueryContext(ctx, `SELECT received_at, source, sender_or_package, body, parse_status, error
		FROM raw_events WHERE source IN (`+marks+`) ORDER BY received_at`, args...)
	if err != nil {
		return "", err
	}
	groups := map[string][]capture{}
	status := map[string]map[string]int{}
	errs := map[string]map[string]int{}
	for rows.Next() {
		var at, source, sender, body, st, errText string
		if err := rows.Scan(&at, &source, &sender, &body, &st, &errText); err != nil {
			rows.Close()
			return "", err
		}
		key := source + " from " + mask.Text(sender)
		t, _ := store.ParseTime(at)
		groups[key] = append(groups[key], capture{Body: body, At: t})
		if status[key] == nil {
			status[key], errs[key] = map[string]int{}, map[string]int{}
		}
		status[key][st]++
		if errText != "" {
			errs[key][errText]++
		}
	}
	rows.Close()

	out, err := templates(groups, people, hidden, minWords)
	if err != nil {
		return "", err
	}
	var head strings.Builder
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&head, "%s: %v", k, status[k])
		if len(errs[k]) > 0 {
			fmt.Fprintf(&head, ", errors %v", errs[k])
		}
		first, last := groups[k][0].At, groups[k][len(groups[k])-1].At
		fmt.Fprintf(&head, ", %s – %s\n", first.Format(time.DateOnly), last.Format(time.DateOnly))
	}
	if len(keys) == 0 {
		head.WriteString("no messages from " + sources + "\n")
	}
	// Parser errors are printed whole: check them for names too.
	for _, w := range tokenRe.FindAllString(head.String(), -1) {
		if k := textutil.Fold(w); (people[k] || hidden[k]) && len([]rune(k)) >= 3 && !commonWord(k) {
			return "", fmt.Errorf("refusing to print: a known name would appear in the error summary")
		}
	}
	return head.String() + out, nil
}
