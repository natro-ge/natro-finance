package main

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"tuxa.ge/finance/internal/ingest"
	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// smsParseStats runs the SMS parsers over a backup and prints counts only,
// plus the templates (rare words hidden) of messages that failed.
func smsParseStats(path, dbPath string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	msgs, err := ReadSMSBackup(f)
	f.Close()
	if err != nil {
		return err
	}
	type key struct{ source, outcome string }
	counts := map[key]int{}
	coverage := map[string]map[string]int{}
	var failed []backupSMS
	for _, m := range msgs {
		source := ingest.DetectSource(ingest.Payload{Type: "sms", Sender: m.Address})
		if source == "" {
			counts[key{"unknown", "skipped"}]++
			continue
		}
		received := time.UnixMilli(m.Date).In(store.Tbilisi)
		ev, err := parse.ParseMessage(parse.Message{Source: source, Body: mask.Text(m.Body), ReceivedAt: received})
		switch {
		case errors.Is(err, parse.ErrNotTransaction):
			counts[key{source, "ignored"}]++
		case err != nil:
			counts[key{source, "FAILED"}]++
			failed = append(failed, m)
		default:
			outcome := ev.Type
			if ev.Declined {
				outcome = "declined"
			}
			counts[key{source, outcome}]++
			c := coverage[source]
			if c == nil {
				c = map[string]int{}
				coverage[source] = c
			}
			c["events"]++
			if ev.Merchant != "" {
				c["merchant"]++
			}
			if ev.Counterparty != "" || ev.CounterpartyCard != "" {
				c["counterparty"]++
			}
			if ev.CardLast4 != "" {
				c["card"]++
			}
			if ev.Balance != nil {
				c["balance"]++
			}
			if ev.Amount == 0 {
				c["ZERO AMOUNT"]++
			}
			if d := ev.At.Sub(received); d > 48*time.Hour || d < -48*time.Hour {
				c["DATE >2 DAYS FROM RECEIPT"]++
			}
			if ev.Currency != "GEL" {
				c["currency "+ev.Currency]++
			}
		}
	}
	keys := make([]key, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].source != keys[j].source {
			return keys[i].source < keys[j].source
		}
		return counts[keys[i]] > counts[keys[j]]
	})
	fmt.Println("## outcomes")
	for _, k := range keys {
		fmt.Printf("  %-8s %-16s %5d\n", k.source, k.outcome, counts[k])
	}
	fmt.Println("\n## field coverage of parsed events")
	for src, c := range coverage {
		var parts []string
		for _, f := range []string{"events", "merchant", "counterparty", "card", "balance", "ZERO AMOUNT", "DATE >2 DAYS FROM RECEIPT"} {
			parts = append(parts, fmt.Sprintf("%s=%d", f, c[f]))
		}
		for f, n := range c {
			if strings.HasPrefix(f, "currency ") {
				parts = append(parts, fmt.Sprintf("%s=%d", f, n))
			}
		}
		fmt.Printf("  %s: %s\n", src, strings.Join(parts, " "))
	}
	if len(failed) == 0 {
		return nil
	}
	// Show failures through the same masked template view.
	tmp, err := os.CreateTemp("", "failed-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	fmt.Fprintln(tmp, `<smses>`)
	for _, m := range failed {
		fmt.Fprintf(tmp, `<sms address=%q date="%d" type="1" body=%q />`+"\n", xmlEsc(m.Address), m.Date, xmlEsc(m.Body))
	}
	fmt.Fprintln(tmp, `</smses>`)
	tmp.Close()
	fmt.Printf("\n## %d failed messages (templates)\n", len(failed))
	return smsInspect(tmp.Name(), dbPath, time.Time{}, 3)
}

func xmlEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\n", "&#10;").Replace(s)
}
