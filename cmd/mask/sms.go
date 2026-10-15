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
			addPeople(ctx, db, people)
			db.Close()
		}
	}

	groups := map[string][]capture{}
	for _, m := range msgs {
		if m.Type == 1 && !time.UnixMilli(m.Date).Before(since) {
			name := m.Address
			if numTok.MatchString(strings.TrimPrefix(name, "+")) && len(name) > 6 {
				name = mask.Text(name) // a phone number
			}
			key := fmt.Sprintf("sender %q", name)
			groups[key] = append(groups[key], capture{Body: m.Body, At: time.UnixMilli(m.Date).In(store.Tbilisi)})
		}
	}
	out, err := templates(groups, people, nil, minWords)
	if err != nil {
		return err
	}
	_, err = os.Stdout.WriteString(out)
	return err
}

// addPeople adds the words of the owner's names and of every counterparty
// that isn't a company to people.
func addPeople(ctx context.Context, q store.Querier, people map[string]bool) {
	owners, _ := store.OwnerNames(ctx, q)
	for _, o := range owners {
		for _, w := range strings.Fields(o) {
			people[textutil.Fold(w)] = true
		}
	}
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT counterparty FROM transactions WHERE counterparty != ''`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var cp string
		rows.Scan(&cp)
		if !mask.IsCompany(cp) {
			for _, w := range strings.Fields(cp) {
				people[textutil.Fold(w)] = true
			}
		}
	}
}

// capture is one message to template.
type capture struct {
	Body string
	At   time.Time
}

// templates prints each group's message templates with counts. Words in
// fewer than minWords messages (default: 2% of the group, at least 8), and
// words of people or of hidden (e.g. merchant names), become ▢. It refuses
// to return output that still contains a known person's name.
func templates(groups map[string][]capture, people, hidden map[string]bool, minWords int) (string, error) {
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(groups[keys[i]]) > len(groups[keys[j]]) })

	var buf strings.Builder
	for _, group := range keys {
		list := groups[group]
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
		}
		tpls := map[string]*tpl{}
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
					case people[k], hidden[k]:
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
			t := tpls[key]
			if t == nil {
				t = &tpl{first: m.At, last: m.At}
				tpls[key] = t
			}
			t.count++
			if m.At.Before(t.first) {
				t.first = m.At
			}
			if m.At.After(t.last) {
				t.last = m.At
			}
		}
		order := make([]string, 0, len(tpls))
		for k := range tpls {
			order = append(order, k)
		}
		sort.Slice(order, func(i, j int) bool { return tpls[order[i]].count > tpls[order[j]].count })

		fmt.Fprintf(&buf, "\n## %s: %d messages, %d templates (words in < %d messages shown as ▢)\n", group, len(list), len(order), minFreq)
		fmt.Fprintf(&buf, "date/time formats: %v\n", shapes)
		for i, k := range order {
			if i == 60 {
				fmt.Fprintf(&buf, "… %d more templates\n", len(order)-60)
				break
			}
			t := tpls[k]
			fmt.Fprintf(&buf, "%5d×  %s – %s\n       %s\n", t.count, t.first.Format("2006-01-02"), t.last.Format("2006-01-02"), k)
		}
	}
	out := buf.String()
	// Final check, word by word: no known name may appear in the output.
	for _, w := range tokenRe.FindAllString(out, -1) {
		if k := textutil.Fold(w); people[k] && len([]rune(k)) >= 3 && !commonWord(k) {
			return "", fmt.Errorf("refusing to print: a known name would appear in the output")
		}
	}
	return out, nil
}

// commonWord lets very short or bank-vocabulary words through the final name check.
func commonWord(w string) bool {
	switch w {
	case "GEL", "USD", "EUR", "TBC", "BOG", "BANK":
		return true
	}
	return false
}
