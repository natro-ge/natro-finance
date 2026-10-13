package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// SMS Backup & Restore (SyncTech) XML: <smses><sms address=… date=… type=… body=…/></smses>.
type backupSMS struct {
	Address string `xml:"address,attr"`
	Date    int64  `xml:"date,attr"` // ms since epoch
	Type    int    `xml:"type,attr"` // 1 = received
	Body    string `xml:"body,attr"`
}

// ReadSMSBackup streams the <sms> elements of a backup file.
func ReadSMSBackup(r io.Reader) ([]backupSMS, error) {
	dec := xml.NewDecoder(r)
	var out []backupSMS
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sms" {
			var m backupSMS
			if err := dec.DecodeElement(&m, &se); err != nil {
				return nil, err
			}
			out = append(out, m)
		}
	}
}

var (
	tokenRe   = regexp.MustCompile(`\d{1,2}[./]\d{1,2}[./]\d{2,4}|\d{1,2}:\d{2}(?::\d{2})?|\d+(?:[.,]\d+)*|[\p{L}][\p{L}\p{M}'’.\-]*|•+|\S`)
	amountTok = regexp.MustCompile(`^\d+[.,]\d{1,2}$|^\d{1,3}(?:,\d{3})+(?:\.\d{2})?$`)
	dateTok   = regexp.MustCompile(`^\d{1,2}[./]\d{1,2}[./]\d{2,4}$`)
	timeTok   = regexp.MustCompile(`^\d{1,2}:\d{2}(?::\d{2})?$`)
	numTok    = regexp.MustCompile(`^\d+$`)
	digitRe   = regexp.MustCompile(`\d`)
)

// smsInspect prints, per sender, the message templates with counts. Rare
// words (merchants, people) become ▢, so only the bank's wording shows.
func smsInspect(path, dbPath string, since time.Time, minWords int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	msgs, err := ReadSMSBackup(f)
	f.Close()
	if err != nil {
		return err
	}

	// People to keep hidden even when frequent: the owner and every transfer counterparty.
	people := map[string]bool{}
	if dbPath != "" {
		ctx := context.Background()
		db, err := store.Open(ctx, dbPath)
		if err == nil {
			owners, _ := store.OwnerNames(ctx, db)
			for _, o := range owners {
				for _, w := range strings.Fields(o) {
					people[textutil.Fold(w)] = true
				}
			}
			rows, err := db.QueryContext(ctx, `SELECT DISTINCT counterparty FROM transactions WHERE counterparty != ''`)
			if err == nil {
				for rows.Next() {
					var cp string
					rows.Scan(&cp)
					if !mask.IsCompany(cp) {
						for _, w := range strings.Fields(cp) {
							people[textutil.Fold(w)] = true
						}
					}
				}
				rows.Close()
			}
			db.Close()
		}
	}

	bySender := map[string][]backupSMS{}
	for _, m := range msgs {
		if m.Type == 1 && !time.UnixMilli(m.Date).Before(since) {
			bySender[m.Address] = append(bySender[m.Address], m)
		}
	}
	senders := make([]string, 0, len(bySender))
	for s := range bySender {
		senders = append(senders, s)
	}
	sort.Slice(senders, func(i, j int) bool { return len(bySender[senders[i]]) > len(bySender[senders[j]]) })

	var buf strings.Builder
	for _, sender := range senders {
		list := bySender[sender]
		// How many messages each word appears in.
		freq := map[string]int{}
		for _, m := range list {
			seen := map[string]bool{}
			for _, t := range tokenRe.FindAllString(mask.Text(m.Body), -1) {
				k := textutil.Fold(t)
				if !seen[k] {
					seen[k] = true
					freq[k]++
				}
			}
		}
		minFreq := max(8, len(list)/50)
		if minWords > 0 {
			minFreq = minWords
		}
		// Date and time formats in use (digits shown as d).
		shapes := map[string]int{}
		for _, m := range list {
			for _, t := range tokenRe.FindAllString(m.Body, -1) {
				if dateTok.MatchString(t) || timeTok.MatchString(t) {
					shapes[digitRe.ReplaceAllString(t, "d")]++
				}
			}
		}

		type tpl struct {
			count       int
			first, last time.Time
			lines       int
		}
		templates := map[string]*tpl{}
		for _, m := range list {
			body := mask.Text(m.Body)
			var parts []string
			for _, line := range strings.Split(body, "\n") {
				var toks []string
				for _, t := range tokenRe.FindAllString(line, -1) {
					k := textutil.Fold(t)
					switch {
					case dateTok.MatchString(t):
						toks = append(toks, "‹date›")
					case timeTok.MatchString(t):
						toks = append(toks, "‹time›")
					case amountTok.MatchString(t):
						toks = append(toks, "‹amt›")
					case numTok.MatchString(t):
						toks = append(toks, "‹"+strconv.Itoa(len(t))+"d›")
					case strings.HasPrefix(t, "•"):
						toks = append(toks, "•")
					case people[k]:
						toks = append(toks, "▢")
					case len([]rune(t)) == 1:
						toks = append(toks, t)
					case freq[k] >= minFreq:
						toks = append(toks, t)
					default:
						toks = append(toks, "▢")
					}
				}
				line := strings.Join(toks, " ")
				for strings.Contains(line, "▢ ▢") {
					line = strings.ReplaceAll(line, "▢ ▢", "▢")
				}
				parts = append(parts, line)
			}
			key := strings.Join(parts, " ⏎ ")
			at := time.UnixMilli(m.Date).In(store.Tbilisi)
			t := templates[key]
			if t == nil {
				t = &tpl{first: at, last: at}
				templates[key] = t
			}
			t.count++
			if at.Before(t.first) {
				t.first = at
			}
			if at.After(t.last) {
				t.last = at
			}
		}
		keys := make([]string, 0, len(templates))
		for k := range templates {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return templates[keys[i]].count > templates[keys[j]].count })

		name := sender
		if numTok.MatchString(strings.TrimPrefix(sender, "+")) && len(sender) > 6 {
			name = mask.Text(sender) // a phone number
		}
		fmt.Fprintf(&buf, "\n## sender %q: %d messages, %d templates (words in < %d messages shown as ▢)\n", name, len(list), len(keys), minFreq)
		fmt.Fprintf(&buf, "date/time formats: %v\n", shapes)
		for i, k := range keys {
			if i == 60 {
				fmt.Fprintf(&buf, "… %d more templates\n", len(keys)-60)
				break
			}
			t := templates[k]
			fmt.Fprintf(&buf, "%5d×  %s – %s\n       %s\n", t.count, t.first.Format("2006-01-02"), t.last.Format("2006-01-02"), k)
		}
	}
	out := buf.String()
	// Final check, word by word: no known name may appear in the output.
	for _, w := range tokenRe.FindAllString(out, -1) {
		if k := textutil.Fold(w); people[k] && len([]rune(k)) >= 3 && !commonWord(k) {
			return fmt.Errorf("refusing to print: a known name would appear in the output")
		}
	}
	_, err = os.Stdout.WriteString(out)
	return err
}

// commonWord lets very short or bank-vocabulary words through the final name check.
func commonWord(w string) bool {
	switch w {
	case "GEL", "USD", "EUR", "TBC", "BOG", "BANK":
		return true
	}
	return false
}
