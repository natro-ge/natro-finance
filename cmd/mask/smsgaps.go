package main

import (
	"fmt"
	"os"
	"sort"
	"time"

	"tuxa.ge/finance/internal/ingest"
	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// smsGapStats checks balance continuity over a backup, the way gap detection
// (PLAN.md 7.4) does: between two SMS of a bank that state a balance, does
// the first balance plus every amount in between equal the second? It prints
// counts and size buckets only, never text.
func smsGapStats(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	msgs, err := ReadSMSBackup(f)
	f.Close()
	if err != nil {
		return err
	}
	type event struct {
		at      time.Time
		amount  int64
		ccy     string
		balance *int64
		bccy    string
	}
	bySource := map[string][]event{}
	for _, m := range msgs {
		source := ingest.DetectSource(ingest.Payload{Type: "sms", Sender: m.Address})
		if source == "" {
			continue
		}
		received := time.UnixMilli(m.Date).In(store.Tbilisi)
		ev, err := parse.ParseMessage(parse.Message{Source: source, Body: mask.Text(m.Body), ReceivedAt: received})
		if err != nil || ev.Declined {
			continue
		}
		bySource[source] = append(bySource[source], event{ev.At, ev.Amount, ev.Currency, ev.Balance, ev.BalanceCcy})
	}
	sources := make([]string, 0, len(bySource))
	for s := range bySource {
		sources = append(sources, s)
	}
	sort.Strings(sources)
	for _, src := range sources {
		evs := bySource[src]
		sort.SliceStable(evs, func(i, j int) bool { return evs[i].at.Before(evs[j].at) })
		withBalance := 0
		for _, e := range evs {
			if e.balance != nil {
				withBalance++
			}
		}
		fmt.Printf("## %s: %d events, %d with a balance\n", src, len(evs), withBalance)
		if withBalance < 2 {
			continue
		}
		type monthCount struct{ checks, gaps int }
		months := map[string]*monthCount{}
		buckets := map[string]int{}
		var checks, ok, unknown int
		var last *int64
		lastCcy := ""
		var sum int64
		mixed := false
		for _, e := range evs {
			if e.balance == nil || last == nil || e.bccy != lastCcy {
				if e.balance != nil {
					last, lastCcy, sum, mixed = e.balance, e.bccy, 0, false
				} else if last != nil {
					sum += e.amount
					mixed = mixed || e.ccy != lastCcy
				}
				continue
			}
			sum += e.amount
			mixed = mixed || e.ccy != lastCcy
			checks++
			mk := e.at.Format("2006-01")
			if months[mk] == nil {
				months[mk] = &monthCount{}
			}
			months[mk].checks++
			diff := *e.balance - (*last + sum)
			last, sum = e.balance, 0
			switch {
			case mixed:
				unknown++
				mixed = false
				continue
			case diff >= -1 && diff <= 1:
				ok++
				continue
			}
			months[mk].gaps++
			sign, a := "+", diff
			if diff < 0 {
				sign, a = "−", -diff
			}
			b := "≥ 100"
			switch {
			case a < 100:
				b = "< 1"
			case a < 1000:
				b = "1–10"
			case a < 10000:
				b = "10–100"
			}
			buckets[sign+" "+b]++
		}
		fmt.Printf("  checks %d: add up %d, foreign currency in between %d, gaps %d\n", checks, ok, unknown, checks-ok-unknown)
		keys := make([]string, 0, len(buckets))
		for b := range buckets {
			keys = append(keys, b)
		}
		sort.Strings(keys)
		for _, b := range keys {
			fmt.Printf("    gap %-10s ₾ %4d\n", b, buckets[b])
		}
		mks := make([]string, 0, len(months))
		for m := range months {
			mks = append(mks, m)
		}
		sort.Strings(mks)
		for _, m := range mks {
			fmt.Printf("    %s: %3d checks, %3d gaps\n", m, months[m].checks, months[m].gaps)
		}
	}
	return nil
}
