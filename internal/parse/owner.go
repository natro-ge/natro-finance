package parse

import (
	"strings"

	"tuxa.ge/finance/internal/textutil"
)

// ownerLabels introduce the account holder's name in a statement's header
// block, e.g. TBC's "ანგარიშის დასახელება ინგლისურად: | Account Name in English: | <name>".
var ownerLabels = map[string]bool{
	"account name in english": true, "account name in georgian": true,
	"ანგარიშის დასახელება ინგლისურად": true, "ანგარიშის დასახელება ქართულად": true,
	"account holder": true, "account holder name": true, "account owner": true,
	"client": true, "client name": true, "customer": true, "customer name": true,
	"ანგარიშის მფლობელი": true, "მფლობელი": true, "კლიენტი": true, "კლიენტის სახელი": true,
	"მომხმარებელი": true,
}

// OwnerNames finds the account holder's names in the label/value blocks of a
// workbook (outside the transaction tables). They identify own transfers and
// must be masked in samples.
func OwnerNames(sheets []Sheet) []string {
	seen := map[string]bool{}
	var out []string
	for _, sh := range sheets {
		limit := min(len(sh.Rows), 40)
		if hdr, _, _ := findHeader(sh.Rows, baseMatcher); hdr >= 0 {
			limit = hdr
		}
		for _, row := range sh.Rows[:limit] {
			if !rowHasLabel(row, ownerLabels) {
				continue
			}
			if v := labelValue(row, ownerLabels); v != "" && !seen[textutil.Fold(v)] {
				seen[textutil.Fold(v)] = true
				out = append(out, v)
			}
		}
	}
	return out
}

func rowHasLabel(row []string, labels map[string]bool) bool {
	for _, c := range row {
		if h, _ := normHeader(c); labels[h] {
			return true
		}
	}
	return false
}

// labelValue returns the last cell of a label row that isn't itself a label
// (bilingual rows have a Georgian and an English label before the value).
func labelValue(row []string, labels map[string]bool) string {
	for i := len(row) - 1; i >= 0; i-- {
		c := strings.TrimSpace(row[i])
		if c == "" || strings.HasSuffix(c, ":") {
			continue
		}
		if h, _ := normHeader(c); labels[h] {
			return ""
		}
		return textutil.CollapseSpaces(c)
	}
	return ""
}
